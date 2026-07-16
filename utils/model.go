/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/ark"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	arkmodel "github.com/volcengine/volcengine-go-sdk/service/arkruntime/model"
)

type CreateChatModelOption func(o *option)

func NewChatModel(ctx context.Context, opts ...CreateChatModelOption) (cm model.ToolCallingChatModel, err error) {
	o := &option{}
	for _, opt := range opts {
		opt(o)
	}

	if modelName := os.Getenv("ARK_MODEL"); modelName != "" {
		if os.Getenv("ARK_API_KEY") == "" {
			return nil, errors.New("ARK_MODEL is set but ARK_API_KEY is empty")
		}
		conf := &ark.ChatModelConfig{
			APIKey:      os.Getenv("ARK_API_KEY"),
			BaseURL:     os.Getenv("ARK_BASE_URL"),
			Region:      os.Getenv("ARK_REGION"),
			Model:       modelName,
			MaxTokens:   o.MaxTokens,
			Temperature: o.Temperature,
			TopP:        o.TopP,
		}
		if o.DisableThinking != nil && *o.DisableThinking {
			conf.Thinking = &arkmodel.Thinking{
				Type: arkmodel.ThinkingTypeDisabled,
			}
		}
		if o.JsonSchema != nil {
			conf.ResponseFormat = &ark.ResponseFormat{
				Type: arkmodel.ResponseFormatJSONSchema,
				JSONSchema: &arkmodel.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:        o.JsonSchema.Name,
					Description: o.JsonSchema.Description,
					Schema:      o.JsonSchema.JSONSchema,
					Strict:      o.JsonSchema.Strict,
				},
			}
		}
		cm, err = ark.NewChatModel(ctx, conf)

	} else if modelName = os.Getenv("OPENAI_MODEL"); modelName != "" {
		if os.Getenv("OPENAI_API_KEY") == "" {
			return nil, errors.New("OPENAI_MODEL is set but OPENAI_API_KEY is empty")
		}
		httpClient, httpErr := newOpenAIHTTPClientFromEnv()
		if httpErr != nil {
			return nil, httpErr
		}
		conf := &openai.ChatModelConfig{
			APIKey: os.Getenv("OPENAI_API_KEY"),
			ByAzure: func() bool {
				return os.Getenv("OPENAI_BY_AZURE") == "true"
			}(),
			BaseURL:     os.Getenv("OPENAI_BASE_URL"),
			HTTPClient:  httpClient,
			Model:       modelName,
			MaxTokens:   o.MaxTokens,
			Temperature: o.Temperature,
			TopP:        o.TopP,
		}
		if err = applyOpenAICompatibilityOptions(conf, o); err != nil {
			return nil, err
		}
		cm, err = openai.NewChatModel(ctx, conf)
	} else {
		return nil, errors.New("no model configured: set ARK_MODEL or OPENAI_MODEL")
	}
	if err != nil {
		return nil, err
	}

	return cm, nil
}

const defaultOpenAIRetryBackoff = 500 * time.Millisecond

type retryTransport struct {
	base       http.RoundTripper
	maxRetries int
	backoff    time.Duration
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}

	current := req
	for attempt := 0; ; attempt++ {
		resp, err := base.RoundTrip(current)
		if err == nil || attempt >= t.maxRetries || !isRetryableTransportError(err) {
			return resp, err
		}
		if req.GetBody == nil {
			return resp, err
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}

		delay := t.backoff * time.Duration(1<<attempt)
		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		case <-timer.C:
		}

		body, bodyErr := req.GetBody()
		if bodyErr != nil {
			return nil, bodyErr
		}
		current = req.Clone(req.Context())
		current.Body = body
	}
}

func isRetryableTransportError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func newOpenAIHTTPClientFromEnv() (*http.Client, error) {
	raw := strings.TrimSpace(os.Getenv("OPENAI_MAX_RETRIES"))
	if raw == "" || raw == "0" {
		return nil, nil
	}
	maxRetries, err := strconv.Atoi(raw)
	if err != nil || maxRetries < 0 || maxRetries > 10 {
		return nil, fmt.Errorf("OPENAI_MAX_RETRIES must be an integer from 0 to 10, got %q", raw)
	}
	return &http.Client{
		Transport: &retryTransport{
			base:       http.DefaultTransport,
			maxRetries: maxRetries,
			backoff:    defaultOpenAIRetryBackoff,
		},
	}, nil
}

func applyOpenAICompatibilityOptions(conf *openai.ChatModelConfig, o *option) error {
	disableThinking := false
	if raw := strings.TrimSpace(os.Getenv("OPENAI_DISABLE_THINKING")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("OPENAI_DISABLE_THINKING must be true or false: %w", err)
		}
		disableThinking = parsed
	}
	if disableThinking && o.DisableThinking != nil && *o.DisableThinking {
		switch format := strings.ToLower(strings.TrimSpace(os.Getenv("OPENAI_THINKING_FORMAT"))); format {
		case "", "deepseek":
			conf.ExtraFields = map[string]any{
				"thinking": map[string]string{"type": "disabled"},
			}
		case "qwen":
			conf.ExtraFields = map[string]any{
				"chat_template_kwargs": map[string]bool{"enable_thinking": false},
			}
		default:
			return fmt.Errorf("OPENAI_THINKING_FORMAT must be deepseek or qwen, got %q", format)
		}
	}

	if o.JsonSchema == nil {
		return nil
	}

	switch mode := strings.ToLower(strings.TrimSpace(os.Getenv("OPENAI_RESPONSE_FORMAT"))); mode {
	case "", "json_schema":
		conf.ResponseFormat = &openai.ChatCompletionResponseFormat{
			Type:       openai.ChatCompletionResponseFormatTypeJSONSchema,
			JSONSchema: o.JsonSchema,
		}
	case "json_object":
		conf.ResponseFormat = &openai.ChatCompletionResponseFormat{
			Type: openai.ChatCompletionResponseFormatTypeJSONObject,
		}
	case "none":
		conf.ResponseFormat = nil
	default:
		return fmt.Errorf("OPENAI_RESPONSE_FORMAT must be json_schema, json_object, or none, got %q", mode)
	}

	return nil
}

type option struct {
	MaxTokens       *int
	Temperature     *float32
	TopP            *float32
	DisableThinking *bool
	JsonSchema      *openai.ChatCompletionResponseFormatJSONSchema
}

func WithMaxTokens(maxTokens int) CreateChatModelOption {
	return func(o *option) {
		o.MaxTokens = &maxTokens
	}
}

func WithTemperature(temp float32) CreateChatModelOption {
	return func(o *option) {
		o.Temperature = &temp
	}
}

func WithTopP(topP float32) CreateChatModelOption {
	return func(o *option) {
		o.TopP = &topP
	}
}

func WithDisableThinking(disable bool) CreateChatModelOption {
	return func(o *option) {
		o.DisableThinking = &disable
	}
}

func WithResponseFormatJsonSchema(schema *openai.ChatCompletionResponseFormatJSONSchema) CreateChatModelOption {
	return func(o *option) {
		o.JsonSchema = schema
	}
}
