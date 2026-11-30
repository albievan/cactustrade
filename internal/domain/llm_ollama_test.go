package domain

import "testing"

// TestOllamaModels: every listed name is one the download accepts, once.
func TestOllamaModels(t *testing.T) {
	seen := map[string]bool{}
	if len(OllamaModels) < 8 {
		t.Fatalf("only %d models", len(OllamaModels))
	}
	for _, m := range OllamaModels {
		if !ValidOllamaModelName(m.Name) || seen[m.Name] || m.Maker == "" || m.Size == "" || m.Note == "" {
			t.Errorf("model %+v", m)
		}
		seen[m.Name] = true
	}
}

func TestValidOllamaModelName(t *testing.T) {
	for name, ok := range map[string]bool{
		"llama3.2": true, "qwen2.5:7b": true, "hf.co/user/repo:Q4_K_M": true, "library/mistral:latest": true,
		"": false, "-rm": false, "a b": false, "../../etc": false, "x;rm": false, "a\nb": false,
	} {
		if ValidOllamaModelName(name) != ok {
			t.Errorf("%q: want %v", name, ok)
		}
	}
}
