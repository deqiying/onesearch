package providers

import (
	"context"
	"net/url"
	"strings"
)

// OpenAIResponses 对接 OpenAI 标准 Responses API（POST /v1/responses），默认启用 web_search 工具。
type OpenAIResponses struct {
	APIURL     string
	APIKey     string
	Model      string
	Stream     bool
	Tools      []map[string]any
	ToolChoice any
	Include    []string
}

func (p OpenAIResponses) Name() string {
	return "OpenAI Responses"
}

func (p OpenAIResponses) Search(ctx context.Context, query, platform string) (string, error) {
	if err := validateOpenAIResponsesBaseURL(p.APIURL); err != nil {
		return "", err
	}
	return responsesSearch(ctx, p.APIURL, p.APIKey, p.Model, p.Tools, p.ToolChoice, p.Include, p.Stream, query, platform)
}

func validateOpenAIResponsesBaseURL(apiURL string) error {
	base := strings.TrimSpace(apiURL)
	if base == "" {
		return nil
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return nil
	}
	path := strings.ToLower(strings.TrimRight(parsed.Path, "/"))
	if strings.HasSuffix(path, "/responses") || strings.HasSuffix(path, "/alpha/search") {
		return &ProviderError{Type: "parameter_error", Message: "openai_responses base_url must be an API root, not a complete endpoint"}
	}
	return nil
}
