package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/inference"
)

// The keys and addresses these tests move around.
const (
	paidKey  = "sk-my-paid-key-123456789"
	paidBase = "https://api.paid.example/v1"
	freshKey = "tok_newnewnewnewnewnew9999"
)

// keyEnv is llmEnv with the custom provider's key exported as given ("" is not exported).
func keyEnv(t *testing.T, custom string) string {
	t.Helper()
	path := llmEnv(t, openAIConfig)
	t.Setenv("MOTITA_CUSTOM_API_KEY", custom)
	if custom == "" {
		_ = os.Unsetenv("MOTITA_CUSTOM_API_KEY")
	}
	return path
}

// asked runs a request and checks its status, and the refusal's code when it has one.
func asked(t *testing.T, srv *Server, method, path, body string, status int, code string) inferenceList {
	t.Helper()
	w := llmCall(t, srv, method, path, body)
	var refusal struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	if w.Code != status || refusal.Code != code {
		t.Errorf("%s %s %s: %d %s, want %d %q", method, path, body, w.Code, w.Body, status, code)
	}
	var v inferenceList
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return v
}

func paidProvider(t *testing.T, srv *Server) {
	t.Helper()
	asked(t, srv, http.MethodPut, "/v1/llm/providers/custom",
		`{"api_key":"`+paidKey+`","base_url":"`+paidBase+`"}`, 200, "")
}

// A key typed once in Settings → Providers exists nowhere else: using a server must not lose it.
func TestUsingAServerKeepsTheKeyItReplaces(t *testing.T) {
	path := keyEnv(t, "")
	srv, _ := llmServer(t, path)
	paidProvider(t, srv)
	asked(t, srv, http.MethodPost, infPath, `{"name":"Box","kind":"openai","base_url":"http://10.0.0.5:8000/v1"}`, 201, "")
	asked(t, srv, http.MethodPost, infPath, `{"name":"api.paid.example","kind":"ollama"}`, 201, "")

	v := asked(t, srv, http.MethodPost, infPath+"/box/use", "", 200, "")
	creds := config.StoredCredentials(path)
	if creds["MOTITA_CUSTOM_API_KEY"] != noKey || len(v.Servers) != 3 {
		t.Fatalf("after use: %+v", v.Servers)
	}
	kept := v.Servers[2]
	if kept.ID != "api-paid-example-2" || kept.BaseURL != paidBase || creds[inference.KeyVariable(kept.ID)] != paidKey {
		t.Errorf("kept = %+v", kept)
	}

	// Going back is using it, and changing between servers of the list adds nothing.
	v = asked(t, srv, http.MethodPost, infPath+"/"+kept.ID+"/use", "", 200, "")
	if config.StoredCredentials(path)["MOTITA_CUSTOM_API_KEY"] != paidKey || !v.Servers[2].InUse {
		t.Errorf("going back = %+v", v.Servers)
	}
	v = asked(t, srv, http.MethodPost, infPath+"/box/use", "", 200, "")
	if len(v.Servers) != 3 {
		t.Errorf("a server of the list was added again: %+v", v.Servers)
	}
}

func TestUsingAnOllamaServerKeepsTheKeyItReplaces(t *testing.T) {
	path := keyEnv(t, "")
	srv, _ := llmServer(t, path)
	for name, value := range map[string]string{
		"MOTITA_OLLAMA_API_KEY": "old", "MOTITA_OLLAMA_BASE_URL": "http://10.0.0.7:11434/v1",
	} {
		if err := config.SetCredential(path, name, value); err != nil {
			t.Fatal(err)
		}
	}
	asked(t, srv, http.MethodPost, infPath, `{"name":"Oll","kind":"ollama","api_key":"okey"}`, 201, "")
	v := asked(t, srv, http.MethodPost, infPath+"/oll/use", "", 200, "")
	if len(v.Servers) != 2 || v.Servers[1].Kind != "ollama" || v.Servers[1].BaseURL != "http://10.0.0.7:11434/v1" {
		t.Errorf("kept = %+v", v.Servers)
	}
}

func TestAKeyThatCannotBeKeptIsNotReplaced(t *testing.T) {
	path := keyEnv(t, "")
	srv, _ := llmServer(t, path)
	paidProvider(t, srv)
	asked(t, srv, http.MethodPost, infPath, `{"name":"Box","kind":"openai","base_url":"http://10.0.0.5:8000/v1"}`, 201, "")

	old := setCredential
	setCredential = func(string, string, string) error { return errors.New("disk full") }
	asked(t, srv, http.MethodPost, infPath+"/box/use", "", 500, "")
	setCredential = old
	if v := asked(t, srv, http.MethodGet, infPath, "", 200, ""); len(v.Servers) != 1 {
		t.Errorf("a failed use left an entry: %+v", v.Servers)
	}

	for i := 1; i < inference.MaxServers; i++ {
		asked(t, srv, http.MethodPost, infPath, `{"name":"s`+strconv.Itoa(i)+`","kind":"ollama"}`, 201, "")
	}
	if w := llmCall(t, srv, http.MethodPost, infPath+"/box/use", ""); w.Code != http.StatusConflict {
		t.Errorf("a full list: %d %s", w.Code, w.Body)
	}
	if config.StoredCredentials(path)["MOTITA_CUSTOM_API_KEY"] != paidKey {
		t.Error("the key was lost")
	}
}

// What wins over a saved key would be sent to the server chosen, and the saved one never used.
func TestUsingAServerRefusesAKeyThatIsNotSavedHere(t *testing.T) {
	srv, _ := llmServer(t, keyEnv(t, "sk-exported"))
	asked(t, srv, http.MethodPost, infPath, `{"name":"Box","kind":"openai","base_url":"http://10.0.0.5:8000/v1"}`, 201, "")
	asked(t, srv, http.MethodPost, infPath+"/box/use", "", 409, "env_key")
	asked(t, srv, http.MethodPut, "/v1/llm/providers/custom", `{"base_url":"http://10.0.0.5:8000/v1"}`, 200, "")
	asked(t, srv, http.MethodPut, "/v1/llm/providers/custom", `{"base_url":"http://10.0.0.6:8000/v1"}`, 409, "env_key")
	// In use through Providers: the edit would take the exported key along.
	asked(t, srv, http.MethodPut, infPath+"/box", `{"base_url":"http://10.0.0.6:8000/v1"}`, 409, "env_key")

	path := keyEnv(t, "")
	body := "llm:\n  provider: custom\n  model: m\n  base_url: https://a.example/v1\n  api_key: sk-in-the-file\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, _ = llmServer(t, path)
	asked(t, srv, http.MethodPut, "/v1/llm/providers/custom", `{"api_key":"sk-typed"}`, 409, "config_key")
}

func TestASavedProviderKeyIsNotSentToAnotherServer(t *testing.T) {
	path := keyEnv(t, "")
	srv, _ := llmServer(t, path)
	paidProvider(t, srv)
	const p = "/v1/llm/providers/custom"
	asked(t, srv, http.MethodPut, p, `{"base_url":"https://other.example/v1"}`, 400, "key_for_new_address")
	asked(t, srv, http.MethodPut, p, `{"base_url":"https://api.paid.example/v2"}`, 200, "")
	asked(t, srv, http.MethodPut, p, `{"base_url":"http://api.paid.example/v2","api_key":"k"}`, 400, "cleartext")
	asked(t, srv, http.MethodPut, p, `{"base_url":"http://api.paid.example/v2","api_key":"none"}`, 200, "")
}

func TestAnEditOfTheServerInUseReachesItsProvider(t *testing.T) {
	path := keyEnv(t, "")
	srv, svc := modelsServer(t, path)
	addedGPU(t, srv)
	asked(t, srv, http.MethodPost, infPath+"/mi-gpu/use", "", 200, "")

	asked(t, srv, http.MethodPut, infPath+"/mi-gpu", `{"api_key":"`+freshKey+`"}`, 200, "")
	if got := config.StoredCredentials(path)["MOTITA_CUSTOM_API_KEY"]; got != freshKey {
		t.Errorf("the provider kept the old key: %q", got)
	}
	if last := svc.refreshed[len(svc.refreshed)-1]; !strings.Contains(last, freshKey) {
		t.Errorf("open conversations were not told: %q", last)
	}

	asked(t, srv, http.MethodPut, infPath+"/mi-gpu", `{"base_url":"http://10.0.0.9:8080/v1"}`, 400, "key_for_new_address")
	v := asked(t, srv, http.MethodPut, infPath+"/mi-gpu",
		`{"base_url":"http://10.0.0.9:8080/v1","api_key":"","model":"llama"}`, 200, "")
	creds := config.StoredCredentials(path)
	if creds["MOTITA_CUSTOM_BASE_URL"] != "http://10.0.0.9:8080/v1" || creds["MOTITA_CUSTOM_API_KEY"] != noKey {
		t.Errorf("the provider stayed behind: %v", creds)
	}
	if !v.Servers[0].InUse || svc.custom[len(svc.custom)-1].Model != "llama" {
		t.Errorf("in use = %+v, model = %+v", v.Servers[0], svc.custom)
	}

	// Another name moves nothing.
	told := len(svc.refreshed)
	asked(t, srv, http.MethodPut, infPath+"/mi-gpu", `{"name":"GPU"}`, 200, "")
	if len(svc.refreshed) != told {
		t.Error("a new name reached the conversations")
	}
}

func TestAnEditThatDoesNotReachItsProviderSaysSo(t *testing.T) {
	path := keyEnv(t, "")
	srv, _ := llmServer(t, path)
	addedGPU(t, srv)
	asked(t, srv, http.MethodPost, infPath+"/mi-gpu/use", "", 200, "")

	oldCustom := setCustom
	setCustom = func(string, config.CustomModel) error { return errors.New("disk full") }
	asked(t, srv, http.MethodPut, infPath+"/mi-gpu", `{"model":"llama"}`, 500, "")
	setCustom = oldCustom

	old := setCredential
	setCredential = func(p, name, value string) error {
		if name == "MOTITA_CUSTOM_API_KEY" {
			return errors.New("disk full")
		}
		return old(p, name, value)
	}
	defer func() { setCredential = old }()
	asked(t, srv, http.MethodPut, infPath+"/mi-gpu", `{"api_key":"`+freshKey+`"}`, 500, "")
}

func TestTheManagedModelsNameIsReserved(t *testing.T) {
	srv, _ := llmServer(t, keyEnv(t, ""))
	asked(t, srv, http.MethodPost, infPath, `{"name":"Motita local","kind":"ollama"}`, 400, "")
}

func TestASavedSpeechKeyIsNotSentToAnotherService(t *testing.T) {
	for _, c := range []struct{ path, variable, other string }{
		{"/v1/voice", config.VoiceKeyVariable, `"base_url":"https://b.example/v1"`},
		{"/v1/voice/tts", config.TTSKeyVariable, `"base_url":"https://b.example/v1"`},
		{"/v1/voice/tts", config.TTSKeyVariable, `"api":"dashscope","base_url":""`},
	} {
		t.Setenv(c.variable, "")
		_ = os.Unsetenv(c.variable)
		path := keyEnv(t, "")
		srv, _ := llmServer(t, path)
		asked(t, srv, http.MethodPut, c.path, `{"enabled":false,"base_url":"https://a.example/v1","api_key":"sk-a"}`, 200, "")
		asked(t, srv, http.MethodPut, c.path, `{"enabled":false,"base_url":"https://a.example/v2"}`, 200, "")
		asked(t, srv, http.MethodPut, c.path, `{"enabled":false,`+c.other+`}`, 400, "key_for_new_address")
		asked(t, srv, http.MethodPut, c.path, `{"enabled":false,`+c.other+`,"api_key":"sk-b"}`, 200, "")

		t.Setenv(c.variable, "sk-exported")
		asked(t, srv, http.MethodPut, c.path,
			`{"enabled":false,"base_url":"https://c.example/v1","api_key":"sk-c"}`, 409, "env_key")
		_ = os.WriteFile(path, []byte("{nope"), 0o600)
		asked(t, srv, http.MethodPut, c.path, `{"enabled":false,"base_url":"https://c.example/v1"}`, 400, "")
	}
}
