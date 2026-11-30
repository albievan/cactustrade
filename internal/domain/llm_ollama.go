package domain

import (
	"regexp"
	"strings"
)

// ollamaModelName is an Ollama model name as `ollama pull` takes it: "llama3.2",
// "qwen2.5:7b", "library/mistral:latest", "hf.co/user/repo:Q4_K_M".
var ollamaModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)

// ValidOllamaModelName reports whether name may be sent to Ollama's pull (R57).
func ValidOllamaModelName(name string) bool {
	return ollamaModelName.MatchString(name) && !strings.Contains(name, "..")
}

// OllamaModel is a model the LLM reviewer page offers to download to an Ollama server (R59,
// D51). Size is the download as Ollama's library lists it (approximate; the server needs about
// that much memory, plus 1–2 GB, to run it).
type OllamaModel struct {
	Name  string // what `ollama pull` takes
	Maker string
	Size  string
	Note  string
}

// OllamaModels is a short, curated list, smallest first: general chat models that can answer
// in JSON, which the reviewer needs. Any other name from ollama.com/library can be typed.
var OllamaModels = []OllamaModel{
	{Name: "llama3.2:1b", Maker: "Meta", Size: "1.3 GB", Note: "Smallest and fastest; weakest judgement. For trying things out."},
	{Name: "qwen2.5:3b", Maker: "Alibaba", Size: "1.9 GB", Note: "Small; good at following an answer format."},
	{Name: "llama3.2", Maker: "Meta", Size: "2.0 GB", Note: "3B. A good first choice on a computer without a graphics card."},
	{Name: "qwen3:4b", Maker: "Alibaba", Size: "2.5 GB", Note: "Small, newer; may think before answering (slower)."},
	{Name: "phi4-mini", Maker: "Microsoft", Size: "2.5 GB", Note: "3.8B; good reasoning for its size."},
	{Name: "gemma3:4b", Maker: "Google", Size: "3.3 GB", Note: "4B; balanced."},
	{Name: "mistral", Maker: "Mistral AI", Size: "4.1 GB", Note: "7B; a well-known all-rounder."},
	{Name: "qwen2.5:7b", Maker: "Alibaba", Size: "4.7 GB", Note: "7B; reliable JSON answers. A good choice with 8 GB of memory free."},
	{Name: "llama3.1:8b", Maker: "Meta", Size: "4.9 GB", Note: "8B; solid general judgement."},
	{Name: "qwen3:8b", Maker: "Alibaba", Size: "5.2 GB", Note: "8B, newer; thinks before answering (slower; raise the time limit)."},
	{Name: "deepseek-r1:8b", Maker: "DeepSeek", Size: "5.2 GB", Note: "Reasoning model: slow, long answers; raise the time limit to 300 s or more."},
	{Name: "gemma3:12b", Maker: "Google", Size: "8.1 GB", Note: "12B; better judgement, needs about 10 GB of memory."},
	{Name: "qwen2.5:14b", Maker: "Alibaba", Size: "9.0 GB", Note: "14B; strong, needs about 11 GB of memory."},
	{Name: "phi4", Maker: "Microsoft", Size: "9.1 GB", Note: "14B; strong reasoning, needs about 11 GB of memory."},
	{Name: "gpt-oss:20b", Maker: "OpenAI", Size: "14 GB", Note: "OpenAI's open model; needs 16 GB of memory or more."},
	{Name: "llama3.3:70b", Maker: "Meta", Size: "43 GB", Note: "Large; only for a server with a big graphics card or 64 GB of memory."},
}
