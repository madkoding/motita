package agent

import (
	"encoding/json"
	"strings"
)

// NextPrefix marks a progress line that is a SNAPSHOT of what the round about to run will do: the
// words of each of its actions, in order, as JSON. Like LivePrefix it is for whoever is watching,
// who sees what comes next before it starts; each action still reports itself when it runs, so a log
// keeps none of these.
const NextPrefix = "next: "

// NextLine renders the words of a round's actions as a progress line.
func NextLine(words []string) string {
	data, _ := json.Marshal(words) // strings only: it cannot fail
	return NextPrefix + string(data)
}

// ParseNextLine reads a line made by NextLine. ok is false for any other line.
func ParseNextLine(line string) (words []string, ok bool) {
	body, found := strings.CutPrefix(line, NextPrefix)
	if !found || json.Unmarshal([]byte(body), &words) != nil {
		return nil, false
	}
	return words, true
}

// IsSnapshot reports whether a progress line only says how something is at this moment - the thought
// or the answer being written, the agents, what comes next. A screen redraws it; a log has no use
// for it, since what matters of each is reported again when it is final.
func IsSnapshot(line string) bool {
	for _, p := range [...]string{LivePrefix, AnswerPrefix, AgentsPrefix, NextPrefix} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// reportNext says what the round is about to do, when it is more than one thing and somebody is
// watching.
func (a *Agent) reportNext(actions []Command) {
	if !a.streamThoughts || len(actions) < 2 {
		return
	}
	words := make([]string, 0, len(actions))
	for _, c := range actions {
		words = append(words, c.doing())
	}
	a.report("%s", NextLine(words))
}
