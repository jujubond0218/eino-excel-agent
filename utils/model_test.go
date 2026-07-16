package utils

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestApplyOpenAICompatibilityOptionsDefaultsToJSONSchema(t *testing.T) {
	schema := &openai.ChatCompletionResponseFormatJSONSchema{Name: "plan"}
	conf := &openai.ChatModelConfig{}

	if err := applyOpenAICompatibilityOptions(conf, &option{JsonSchema: schema}); err != nil {
		t.Fatal(err)
	}
	if conf.ResponseFormat == nil || conf.ResponseFormat.Type != openai.ChatCompletionResponseFormatTypeJSONSchema {
		t.Fatalf("expected json_schema response format, got %#v", conf.ResponseFormat)
	}
	if conf.ResponseFormat.JSONSchema != schema {
		t.Fatal("expected the supplied JSON schema to be preserved")
	}
}

func TestApplyOpenAICompatibilityOptionsForDeepSeek(t *testing.T) {
	t.Setenv("OPENAI_RESPONSE_FORMAT", "json_object")
	t.Setenv("OPENAI_DISABLE_THINKING", "true")
	disableThinking := true
	conf := &openai.ChatModelConfig{}

	err := applyOpenAICompatibilityOptions(conf, &option{
		DisableThinking: &disableThinking,
		JsonSchema:      &openai.ChatCompletionResponseFormatJSONSchema{Name: "plan"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if conf.ResponseFormat == nil || conf.ResponseFormat.Type != openai.ChatCompletionResponseFormatTypeJSONObject {
		t.Fatalf("expected json_object response format, got %#v", conf.ResponseFormat)
	}
	thinking, ok := conf.ExtraFields["thinking"].(map[string]string)
	if !ok || thinking["type"] != "disabled" {
		t.Fatalf("expected disabled thinking field, got %#v", conf.ExtraFields)
	}
}

func TestApplyOpenAICompatibilityOptionsForQwen(t *testing.T) {
	t.Setenv("OPENAI_RESPONSE_FORMAT", "json_object")
	t.Setenv("OPENAI_DISABLE_THINKING", "true")
	t.Setenv("OPENAI_THINKING_FORMAT", "qwen")
	disableThinking := true
	conf := &openai.ChatModelConfig{}

	err := applyOpenAICompatibilityOptions(conf, &option{
		DisableThinking: &disableThinking,
		JsonSchema:      &openai.ChatCompletionResponseFormatJSONSchema{Name: "plan"},
	})
	if err != nil {
		t.Fatal(err)
	}
	kwargs, ok := conf.ExtraFields["chat_template_kwargs"].(map[string]bool)
	if !ok || kwargs["enable_thinking"] {
		t.Fatalf("expected Qwen thinking to be disabled, got %#v", conf.ExtraFields)
	}
	if conf.ResponseFormat == nil || conf.ResponseFormat.Type != openai.ChatCompletionResponseFormatTypeJSONObject {
		t.Fatalf("expected json_object response format, got %#v", conf.ResponseFormat)
	}
}

func TestApplyOpenAICompatibilityOptionsRejectsInvalidThinkingFormat(t *testing.T) {
	t.Setenv("OPENAI_DISABLE_THINKING", "true")
	t.Setenv("OPENAI_THINKING_FORMAT", "unknown")
	disableThinking := true
	conf := &openai.ChatModelConfig{}

	err := applyOpenAICompatibilityOptions(conf, &option{DisableThinking: &disableThinking})
	if err == nil {
		t.Fatal("expected invalid OPENAI_THINKING_FORMAT to fail")
	}
}

func TestApplyOpenAICompatibilityOptionsRejectsInvalidResponseFormat(t *testing.T) {
	t.Setenv("OPENAI_RESPONSE_FORMAT", "yaml")
	conf := &openai.ChatModelConfig{}

	err := applyOpenAICompatibilityOptions(conf, &option{
		JsonSchema: &openai.ChatCompletionResponseFormatJSONSchema{Name: "plan"},
	})
	if err == nil {
		t.Fatal("expected invalid OPENAI_RESPONSE_FORMAT to fail")
	}
}

func TestRetryTransportReplaysRequestAfterEOF(t *testing.T) {
	attempts := 0
	transport := &retryTransport{
		maxRetries: 2,
		backoff:    time.Millisecond,
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, io.EOF
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}),
	}
	req, err := http.NewRequest(http.MethodPost, "https://example.com", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if attempts != 2 {
		t.Fatalf("expected one retry, got %d attempts", attempts)
	}
}

func TestNewOpenAIHTTPClientRejectsInvalidRetries(t *testing.T) {
	t.Setenv("OPENAI_MAX_RETRIES", "many")
	if _, err := newOpenAIHTTPClientFromEnv(); err == nil {
		t.Fatal("expected invalid retry count to fail")
	}
}
