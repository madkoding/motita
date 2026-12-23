package policy

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/madkoding/motita/internal/protect"
)

// pythons are the names a Python interpreter is run under.
var pythons = map[string]bool{"python": true, "python3": true}

// pythonPlainFlags are the interpreter's own options that take no value and change nothing about
// what runs: unbuffered output, no bytecode files, isolated mode, quiet, optimise.
var pythonPlainFlags = regexp.MustCompile(`^-[BEIOqsu]+$`)

// pythonToolModules are the modules that are a known program run another way: `python3 -m pytest`
// is pytest, `python3 -m pip install x` is pip. They are judged as that program, so pip's install
// is still asked about and pytest still runs.
var pythonToolModules = map[string]bool{
	"pip": true, "pytest": true, "mypy": true, "black": true, "ruff": true, "isort": true,
	"pylint": true, "flake8": true,
}

// pythonLocalModules are the standard modules whose work is the project in front of them: its
// tests, a virtual environment in it, its bytecode, a JSON file read out pretty. None of them
// opens the network; `http.server` is left out because it does.
var pythonLocalModules = map[string]bool{
	"unittest": true, "venv": true, "json.tool": true, "compileall": true, "py_compile": true,
	"doctest": true, "coverage": true, "timeit": true, "cProfile": true, "profile": true,
	"tabnanny": true,
}

// pythonReadingModules are the local modules that only read what they are given and print: they
// run none of the project's code, so they are reads even where nothing confines what runs.
var pythonReadingModules = map[string]bool{"json.tool": true, "tabnanny": true}

// pythonDecision judges a Python interpreter by what it was handed, where that can be read:
// `-m MODULE` by the module, and `-c CODE` by the code when it only computes and reads.
// Anything else, including any other flag before them, is left to the rules after it.
func (m Mode) pythonDecision(name string, args []string, dir string) (Decision, bool) {
	if !pythons[name] {
		return Decision{}, false
	}
	i := 0
	for i < len(args) && pythonPlainFlags.MatchString(args[i]) {
		i++
	}
	if i+1 >= len(args) {
		return Decision{}, false
	}
	switch args[i] {
	case "-m":
		return m.pythonModuleDecision(name, args[i+1], args[i+2:], dir)
	case "-c":
		return pythonInlineDecision(name, args[i+1], args[i+2:], dir)
	}
	return Decision{}, false
}

// pythonModuleDecision judges `python3 -m MODULE ARGS`.
func (m Mode) pythonModuleDecision(name, module string, rest []string, dir string) (Decision, bool) {
	if pythonToolModules[module] {
		d := m.decisionFor(module, rest, dir)
		d.Reason = fmt.Sprintf("%s -m %s is judged as %s: %s", name, module, module, d.Reason)
		return d, true
	}
	if !pythonLocalModules[module] {
		return Decision{}, false
	}
	var paths []string
	for _, a := range rest {
		if p, ok := pathOperand(a); ok {
			paths = append(paths, p)
		}
	}
	if outside := firstOutside(paths, dir); outside != "" {
		return Decision{Ask, fmt.Sprintf("%s -m %s works on %q, which is outside the directory this "+
			"task works in (%s)", name, module, outside, dir), "script-outside-workspace", false}, true
	}
	rule := "local-tool"
	if pythonReadingModules[module] {
		rule = "reader"
	}
	return Decision{Allow, fmt.Sprintf("%s -m %s is a standard module that works on the workspace",
		name, module), rule, false}, true
}

// pythonSafeModules are the standard modules inline code may import and still be read as code
// that only computes: none of them writes, runs a program or opens the network.
var pythonSafeModules = map[string]bool{
	"json": true, "math": true, "re": true, "sys": true, "statistics": true, "datetime": true,
	"collections": true, "itertools": true, "functools": true, "string": true, "textwrap": true,
	"pprint": true, "decimal": true, "fractions": true, "base64": true, "hashlib": true, "csv": true,
	"unicodedata": true, "random": true, "time": true, "operator": true, "heapq": true,
	"bisect": true, "struct": true, "binascii": true, "calendar": true, "difflib": true,
}

// pythonSysReads are the attributes of sys that inline code may use: its input, its output, its
// arguments and what it says about itself.
var pythonSysReads = map[string]bool{
	"stdin": true, "stdout": true, "stderr": true, "argv": true, "version": true,
	"version_info": true, "platform": true, "exit": true, "maxsize": true, "byteorder": true,
}

var (
	pyImportKw  = regexp.MustCompile(`\bimport\b`)
	pyImportOf  = regexp.MustCompile(`^import\s+([\w.]+(?:\s+as\s+\w+)?(?:\s*,\s*[\w.]+(?:\s+as\s+\w+)?)*)`)
	pyFromImp   = regexp.MustCompile(`\bfrom\s+([\w.]+)\s+import\b`)
	pySysAttr   = regexp.MustCompile(`\bsys\s*\.\s*(\w+)`)
	pyOpen      = regexp.MustCompile(`\bopen\b`)
	pyReadOpen  = regexp.MustCompile(`\bopen\(\s*(?:'([^'\\]*)'|"([^"\\]*)")\s*(?:,\s*(?:mode\s*=\s*)?['"](?:r|rb|rt)['"]\s*)?(?:,\s*encoding\s*=\s*['"][\w-]+['"]\s*)?\)`)
	pyLiteral   = regexp.MustCompile(`'([^'\\]*)'|"([^"\\]*)"`)
	pyForbidden = regexp.MustCompile(`__|(?:^|[^\w])_\w|\b(?:exec|eval|compile|getattr|setattr|` +
		`delattr|globals|locals|vars|breakpoint\w*|help|attrgetter|methodcaller|modules|os|subprocess|shutil|socket|` +
		`builtins|importlib|ctypes|pty|urllib|http|requests|pathlib|tempfile|io|posix|nt|inspect|` +
		`types|gc|pickle|marshal|fileinput|signal|threading|multiprocessing|asyncio|` +
		`f_\w+|gi_\w+|tb_\w+|cr_\w+|ag_\w+|co_\w+)\b`)
)

// pythonInlineDecision allows `python3 -c CODE` when the code can be read to only compute, read
// its input and read files in the workspace: it imports only modules that do no more, opens files
// only to read them by a name written in the code, and reaches none of the ways Python has to get
// at the rest (dunders, getattr, eval, sys.modules). Code it cannot read that way is not allowed
// here, and the rule after it asks, as it always did.
func pythonInlineDecision(name, code string, rest []string, dir string) (Decision, bool) {
	if strings.TrimSpace(code) == "" || pyForbidden.MatchString(code) {
		return Decision{}, false
	}
	if !pythonImportsSafe(code) {
		return Decision{}, false
	}
	for _, mm := range pySysAttr.FindAllStringSubmatch(code, -1) {
		if !pythonSysReads[mm[1]] {
			return Decision{}, false
		}
	}
	if len(pyOpen.FindAllString(code, -1)) != len(pyReadOpen.FindAllString(code, -1)) {
		return Decision{}, false
	}
	paths := append([]string{}, rest...)
	for _, mm := range pyLiteral.FindAllStringSubmatch(code, -1) {
		if lit := mm[1] + mm[2]; strings.ContainsAny(lit, `/\`) || strings.HasPrefix(lit, "~") {
			paths = append(paths, lit)
		}
	}
	for _, p := range paths {
		if firstOutside([]string{p}, dir) != "" || protect.Secret(p) {
			return Decision{}, false
		}
	}
	return Decision{Allow, fmt.Sprintf("the code %s -c runs only computes and reads the workspace",
		name), "inline-read", false}, true
}

// pythonImportsSafe says every import in the code names only modules in pythonSafeModules, and
// that every `import` in it could be read as one: a word import the code uses some other way is
// not read past.
func pythonImportsSafe(code string) bool {
	from := map[int]bool{}
	for _, loc := range pyFromImp.FindAllStringSubmatchIndex(code, -1) {
		mod := code[loc[2]:loc[3]]
		if mod == "sys" || !pythonSafeModules[mod] {
			return false
		}
		from[loc[1]-len("import")] = true
	}
	for _, loc := range pyImportKw.FindAllStringIndex(code, -1) {
		if from[loc[0]] {
			continue
		}
		mm := pyImportOf.FindStringSubmatch(code[loc[0]:])
		if mm == nil {
			return false
		}
		for _, part := range strings.Split(mm[1], ",") {
			if !pythonSafeModules[strings.Fields(part)[0]] {
				return false
			}
		}
	}
	return true
}
