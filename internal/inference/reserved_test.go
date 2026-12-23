package inference

import (
	"strings"
	"testing"
)

// The list shows Motita's own local model under this id: a server with it could not be told apart.
func TestTheManagedModelsNameIsReserved(t *testing.T) {
	why := Check(Server{Name: "Motita Local", Kind: "ollama", BaseURL: "http://127.0.0.1:11434/v1"})
	if !strings.Contains(why, "local model") {
		t.Errorf("check = %q", why)
	}
}
