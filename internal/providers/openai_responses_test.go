package providers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/deqiying/onesearch/internal/sources"
)

func TestOpenAIResponsesStandardWireAndSources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			t.Fatalf("request = %s %s, want POST /v1/responses", r.Method, r.URL.Path)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["model"] != "gpt-test" || payload["instructions"] != SearchPrompt || payload["stream"] != false {
			t.Fatalf("payload = %#v", payload)
		}
		if payload["tool_choice"] != "required" {
			t.Fatalf("tool_choice = %#v, want required", payload["tool_choice"])
		}
		tools, ok := payload["tools"].([]any)
		if !ok || len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search" {
			t.Fatalf("tools = %#v, want web_search", payload["tools"])
		}
		include, ok := payload["include"].([]any)
		if !ok || !reflect.DeepEqual(include, []any{"web_search_call.action.sources"}) {
			t.Fatalf("include = %#v, want [web_search_call.action.sources]", payload["include"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"output": [
				{
					"type": "web_search_call",
					"action": {
						"type": "search",
						"sources": [
							{"type": "url", "url": "https://example.com/cited"},
							{"type": "url", "url": "https://example.com/extra"}
						]
					}
				},
				{
					"type": "message",
					"content": [
						{
							"type": "output_text",
							"text": "standard responses answer",
							"annotations": [
								{"type": "url_citation", "url": "https://example.com/cited", "title": "Cited Docs"}
							]
						}
					]
				}
			]
		}`))
	}))
	defer server.Close()

	got, err := (OpenAIResponses{
		APIURL:     server.URL,
		APIKey:     "key",
		Model:      "gpt-test",
		Tools:      []map[string]any{{"type": "web_search"}},
		ToolChoice: "required",
		Include:    []string{"web_search_call.action.sources"},
	}).Search(t.Context(), "query", "")
	if err != nil {
		t.Fatal(err)
	}
	answer, gotSources := sources.SplitAnswerAndSources(got)
	if answer != "standard responses answer" {
		t.Fatalf("answer = %q", answer)
	}
	wantSources := []map[string]any{
		{"url": "https://example.com/cited", "title": "Cited Docs"},
		{"url": "https://example.com/extra"},
	}
	if !reflect.DeepEqual(gotSources, wantSources) {
		t.Fatalf("sources = %#v, want %#v", gotSources, wantSources)
	}
}

func TestOpenAIResponsesSSEPreservesCompletedAndActionSources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["stream"] != true {
			t.Fatalf("stream = %#v, want true", payload["stream"])
		}
		if _, ok := payload["include"]; ok {
			t.Fatalf("include should be omitted when nil: %#v", payload)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"streamed\"}\n\n"))
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\" answer\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"web_search_call\",\"action\":{\"sources\":[{\"type\":\"url\",\"url\":\"https://example.com/extra\"}]}},{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"streamed answer\",\"annotations\":[{\"type\":\"url_citation\",\"url\":\"https://example.com/cited\",\"title\":\"Cited\"}]}]}]}}\n\n"))
	}))
	defer server.Close()

	got, err := (OpenAIResponses{
		APIURL:     server.URL,
		APIKey:     "key",
		Model:      "gpt-test",
		Stream:     true,
		Tools:      []map[string]any{{"type": "web_search"}},
		ToolChoice: "required",
	}).Search(t.Context(), "query", "")
	if err != nil {
		t.Fatal(err)
	}
	answer, gotSources := sources.SplitAnswerAndSources(got)
	if answer != "streamed answer" {
		t.Fatalf("answer = %q", answer)
	}
	wantSources := []map[string]any{
		{"url": "https://example.com/cited", "title": "Cited"},
		{"url": "https://example.com/extra"},
	}
	if !reflect.DeepEqual(gotSources, wantSources) {
		t.Fatalf("sources = %#v, want %#v", gotSources, wantSources)
	}
}

func TestOpenAIResponsesRejectsCompleteEndpointBaseURL(t *testing.T) {
	for _, suffix := range []string{"/v1/responses", "/v1/alpha/search"} {
		t.Run(suffix, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
			}))
			defer server.Close()

			_, err := (OpenAIResponses{APIURL: server.URL + suffix, APIKey: "key", Model: "gpt-test"}).Search(t.Context(), "query", "")
			errorType, message := ErrorPayload(err)
			if errorType != "parameter_error" || !strings.Contains(message, "openai_responses") {
				t.Fatalf("errorType=%q message=%q", errorType, message)
			}
			if calls != 0 {
				t.Fatalf("calls = %d, want 0", calls)
			}
		})
	}
}
