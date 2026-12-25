package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/deqiying/onesearch/internal/sources"
)

func TestOpenAIEndpointURLAddsV1WhenMissing(t *testing.T) {
	got := openAIEndpointURL("https://relay.example.com/openai", "responses")
	want := "https://relay.example.com/openai/v1/responses"
	if got != want {
		t.Fatalf("endpoint = %q, want %q", got, want)
	}
}

func TestOpenAIEndpointURLDoesNotDuplicateV1(t *testing.T) {
	got := openAIEndpointURL("https://relay.example.com/openai/v1/", "/responses")
	want := "https://relay.example.com/openai/v1/responses"
	if got != want {
		t.Fatalf("endpoint = %q, want %q", got, want)
	}
}

func TestOpenAICompatibleParsesJSONAndSSE(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path = %q, want /v1/chat/completions", r.URL.Path)
		}
		if calls == 1 {
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if _, ok := payload["tools"]; ok {
				t.Fatalf("default chat payload should not include tools: %#v", payload)
			}
			if _, ok := payload["tool_choice"]; ok {
				t.Fatalf("default chat payload should not include tool_choice: %#v", payload)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"json ok"}}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"sse\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\" ok\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	jsonText, err := (OpenAICompatible{APIURL: server.URL, APIKey: "key", Model: "gpt-test"}).Search(context.Background(), "q", "")
	if err != nil {
		t.Fatal(err)
	}
	if jsonText != "json ok" {
		t.Fatalf("json response = %q", jsonText)
	}
	sseText, err := (OpenAICompatible{APIURL: server.URL, APIKey: "key", Model: "gpt-test", Stream: true}).Search(context.Background(), "q", "")
	if err != nil {
		t.Fatal(err)
	}
	if sseText != "sse ok" {
		t.Fatalf("sse response = %q", sseText)
	}
}

func TestOpenAICompatibleSendsConfiguredToolsAndToolChoice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["tool_choice"] != "auto" {
			t.Fatalf("tool_choice = %#v, want auto", payload["tool_choice"])
		}
		if tools, ok := payload["tools"].([]any); !ok || len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search" {
			t.Fatalf("tools = %#v, want web_search", payload["tools"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	got, err := (OpenAICompatible{APIURL: server.URL, APIKey: "key", Model: "gpt-test", Tools: []map[string]any{{"type": "web_search"}}, ToolChoice: "auto"}).Search(context.Background(), "q", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" {
		t.Fatalf("response = %q, want ok", got)
	}
}

func TestOpenAICompatibleSendsWebSearchOptionsAndParsesURLCitations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		wantOpts := map[string]any{"search_context_size": "medium"}
		if !reflect.DeepEqual(payload["web_search_options"], wantOpts) {
			t.Fatalf("web_search_options = %#v, want %#v", payload["web_search_options"], wantOpts)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"message": {
					"content": "cited answer",
					"annotations": [
						{"type": "url_citation", "url_citation": {"url": "https://example.com/a", "title": "Example A"}},
						{"type": "url_citation", "url": "https://example.com/b", "title": "Example B"}
					]
				}
			}],
			"citations": ["https://example.com/a", "https://example.com/c"]
		}`))
	}))
	defer server.Close()

	got, err := (OpenAICompatible{
		APIURL:           server.URL,
		APIKey:           "key",
		Model:            "gpt-5-search-api",
		WebSearchOptions: map[string]any{"search_context_size": "medium"},
	}).Search(context.Background(), "q", "")
	if err != nil {
		t.Fatal(err)
	}
	answer, gotSources := sources.SplitAnswerAndSources(got)
	if answer != "cited answer" {
		t.Fatalf("answer = %q", answer)
	}
	wantSources := []map[string]any{
		{"url": "https://example.com/a", "title": "Example A"},
		{"url": "https://example.com/c"},
		{"url": "https://example.com/b", "title": "Example B"},
	}
	if len(gotSources) != len(wantSources) {
		t.Fatalf("sources = %#v, want %d items", gotSources, len(wantSources))
	}
	seen := map[string]string{}
	for _, s := range gotSources {
		urlValue, _ := s["url"].(string)
		titleValue, _ := s["title"].(string)
		seen[urlValue] = titleValue
	}
	if seen["https://example.com/b"] != "Example B" {
		t.Fatalf("missing flat url_citation: %#v", gotSources)
	}
	if _, ok := seen["https://example.com/a"]; !ok {
		t.Fatalf("missing nested url_citation: %#v", gotSources)
	}
	if _, ok := seen["https://example.com/c"]; !ok {
		t.Fatalf("missing legacy citation: %#v", gotSources)
	}
}

func TestOpenAICompatibleSSECollectsAnnotationsAndCitations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello \"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"world\",\"annotations\":[{\"type\":\"url_citation\",\"url_citation\":{\"url\":\"https://example.com/sse\",\"title\":\"SSE Doc\"}}]}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	got, err := (OpenAICompatible{APIURL: server.URL, APIKey: "key", Model: "gpt-test", Stream: true}).Search(context.Background(), "q", "")
	if err != nil {
		t.Fatal(err)
	}
	answer, gotSources := sources.SplitAnswerAndSources(got)
	if answer != "hello world" {
		t.Fatalf("answer = %q", answer)
	}
	want := []map[string]any{{"url": "https://example.com/sse", "title": "SSE Doc"}}
	if !reflect.DeepEqual(gotSources, want) {
		t.Fatalf("sources = %#v, want %#v", gotSources, want)
	}
}

func TestHTTPErrorClassifiesUpstreamJSON(t *testing.T) {
	err := &HTTPError{
		StatusCode:   http.StatusBadGateway,
		Status:       "502 Bad Gateway",
		Body:         `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`,
		ProviderType: "upstream_error",
		Message:      "Upstream request failed",
	}
	errorType, message := ErrorPayload(err)
	if errorType != "upstream_error" || !strings.Contains(message, "HTTP 502") {
		t.Fatalf("errorType=%q message=%q", errorType, message)
	}
}
