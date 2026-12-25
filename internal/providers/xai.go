package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/deqiying/onesearch/internal/app"
)

type XAIResponses struct {
	APIURL     string
	APIKey     string
	Model      string
	Tools      []map[string]any
	ToolChoice any
}

func (p XAIResponses) Name() string {
	return "xAI Responses"
}

func (p XAIResponses) Search(ctx context.Context, query, platform string) (string, error) {
	return responsesSearch(ctx, p.APIURL, p.APIKey, p.Model, p.Tools, p.ToolChoice, nil, false, query, platform)
}

func responsesSearch(ctx context.Context, apiURL, apiKey, model string, tools []map[string]any, toolChoice any, include []string, stream bool, query, platform string) (string, error) {
	platformPrompt := ""
	if strings.TrimSpace(platform) != "" {
		platformPrompt = "\n\nYou should search the web for the information you need, and focus on these platform: " + platform + "\n"
	}
	payload := map[string]any{
		"model":        model,
		"instructions": SearchPrompt,
		"input": []map[string]string{
			{"role": "user", "content": localTimeContext() + "\n" + query + platformPrompt},
		},
		"stream": stream,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	if toolChoice != nil {
		payload["tool_choice"] = toolChoice
	}
	if len(include) > 0 {
		payload["include"] = include
	}
	data, header, err := postOpenAIResponse(ctx, apiURL, apiKey, payload)
	if err != nil {
		return "", err
	}
	if isSSEBody(header, data) {
		return parseResponsesSSE(data)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		return "", err
	}
	return parseResponsesOutput(body)
}

func postOpenAIResponse(ctx context.Context, apiURL, apiKey string, payload any) ([]byte, http.Header, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openAIEndpointURL(apiURL, "responses"), strings.NewReader(string(body)))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", app.UserAgent)
	resp, err := Client(120 * time.Second).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errorType, message := extractProviderError(data)
		return nil, resp.Header, &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: trimBody(data, 500), ProviderType: errorType, Message: message}
	}
	return data, resp.Header, nil
}

func parseResponsesOutput(data map[string]any) (string, error) {
	if errorType, message := extractProviderErrorFromMap(data); errorType != "" || message != "" {
		return "", &ProviderError{Type: errorType, Message: message}
	}
	var textParts []string
	output, _ := data["output"].([]any)
	for _, rawItem := range output {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		content, _ := item["content"].([]any)
		for _, rawContent := range content {
			part, ok := rawContent.(map[string]any)
			if !ok || part["type"] != "output_text" {
				continue
			}
			if text, ok := part["text"].(string); ok && strings.TrimSpace(text) != "" {
				textParts = append(textParts, strings.TrimSpace(text))
			}
		}
	}
	answer := strings.Join(textParts, "\n\n")
	sources := extractResponsesSources(data)
	return appendSourcesTrailer(answer, sources), nil
}

// extractResponsesSources 按“内联 url_citation 优先、web_search_call.action.sources 补充”的顺序提取并去重来源，
// 避免前置 web_search_call 中无 title 的条目覆盖后置 url_citation 中的标题。
func extractResponsesSources(data map[string]any) []map[string]any {
	if data == nil {
		return nil
	}
	var sources []map[string]any
	seen := map[string]struct{}{}
	addSource := func(rawURL, title string) {
		rawURL = strings.TrimSpace(rawURL)
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			return
		}
		if _, ok := seen[rawURL]; ok {
			return
		}
		seen[rawURL] = struct{}{}
		source := map[string]any{"url": rawURL}
		if title = strings.TrimSpace(title); title != "" {
			source["title"] = title
		}
		sources = append(sources, source)
	}

	output, _ := data["output"].([]any)
	for _, rawItem := range output {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		content, _ := item["content"].([]any)
		for _, rawContent := range content {
			part, ok := rawContent.(map[string]any)
			if !ok || part["type"] != "output_text" {
				continue
			}
			annotations, _ := part["annotations"].([]any)
			for _, rawAnnotation := range annotations {
				annotation, ok := rawAnnotation.(map[string]any)
				if !ok || annotation["type"] != "url_citation" {
					continue
				}
				urlValue, _ := annotation["url"].(string)
				titleValue, _ := annotation["title"].(string)
				addSource(urlValue, titleValue)
			}
		}
	}
	for _, rawItem := range output {
		item, ok := rawItem.(map[string]any)
		if !ok || item["type"] != "web_search_call" {
			continue
		}
		action, ok := item["action"].(map[string]any)
		if !ok {
			continue
		}
		actionSources, _ := action["sources"].([]any)
		for _, rawSource := range actionSources {
			entry, ok := rawSource.(map[string]any)
			if !ok {
				continue
			}
			urlValue, _ := entry["url"].(string)
			titleValue, _ := entry["title"].(string)
			addSource(urlValue, titleValue)
		}
	}
	return sources
}

func appendSourcesTrailer(answer string, sources []map[string]any) string {
	answer = strings.TrimSpace(answer)
	if answer == "" || len(sources) == 0 {
		return answer
	}
	encoded, err := json.Marshal(sources)
	if err != nil {
		return answer
	}
	return answer + "\n\nsources(" + string(encoded) + ")"
}

func parseResponsesSSE(data []byte) (string, error) {
	var text strings.Builder
	var terminal map[string]any
	var eventSources []map[string]any
	seenEventURLs := map[string]struct{}{}
	for _, event := range parseSSEEvents(data) {
		payload := strings.TrimSpace(event.Data)
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var item map[string]any
		if err := json.Unmarshal([]byte(payload), &item); err != nil {
			continue
		}
		eventType := firstNonEmpty(stringValue(item["type"]), event.Type)
		if eventType == "response.failed" {
			errorType, message := extractProviderErrorFromMap(item)
			return "", &ProviderError{Type: firstNonEmpty(errorType, "upstream_error"), Message: firstNonEmpty(message, "Responses stream failed")}
		}
		if eventType == "response.output_text.delta" {
			text.WriteString(stringValue(item["delta"]))
			continue
		}
		if eventType == "response.output_text.annotation.added" {
			if annotation, ok := item["annotation"].(map[string]any); ok && annotation["type"] == "url_citation" {
				urlValue := strings.TrimSpace(stringValue(annotation["url"]))
				if (strings.HasPrefix(urlValue, "http://") || strings.HasPrefix(urlValue, "https://")) && urlValue != "" {
					if _, exists := seenEventURLs[urlValue]; !exists {
						seenEventURLs[urlValue] = struct{}{}
						source := map[string]any{"url": urlValue}
						if title := strings.TrimSpace(stringValue(annotation["title"])); title != "" {
							source["title"] = title
						}
						eventSources = append(eventSources, source)
					}
				}
			}
			continue
		}
		if strings.HasPrefix(eventType, "response.completed") || eventType == "response.done" {
			terminal = item
		}
	}
	var terminalResponse map[string]any
	if terminal != nil {
		if response, ok := terminal["response"].(map[string]any); ok {
			terminalResponse = response
		} else {
			terminalResponse = terminal
		}
	}
	if text.String() != "" {
		sources := extractResponsesSources(terminalResponse)
		if len(sources) == 0 {
			sources = eventSources
		}
		return appendSourcesTrailer(text.String(), sources), nil
	}
	if terminalResponse != nil {
		return parseResponsesOutput(terminalResponse)
	}
	return "", nil
}
