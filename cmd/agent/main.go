package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

const openRouterURL = "https://openrouter.ai/api/v1/chat/completions"

type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAITool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

func main() {
	cfg, err := config.Load("config.yml")
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	client := fudo.New(
		cfg.Fudo.BaseURL,
		cfg.Fudo.Login,
		cfg.Fudo.Password,
		time.Duration(cfg.HTTP.TimeoutSeconds)*time.Second,
	)

	defs := tools.All(client)
	oaTools := toOpenAITools(defs)
	defsByName := make(map[string]tools.Definition, len(defs))
	for _, d := range defs {
		defsByName[d.Name] = d
	}

	fmt.Println("Agent FUDO — Autentiko French Tacos")
	fmt.Printf("Modèle : %s\n", cfg.Agent.Model)
	fmt.Println("Entrez votre question (Ctrl+D pour quitter) :")

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("\n> ")
		if !scanner.Scan() {
			break
		}
		query := scanner.Text()
		if query == "" {
			continue
		}

		answer, err := runConversation(
			context.Background(),
			cfg.Agent.OpenRouterAPIKey,
			cfg.Agent.Model,
			[]message{{Role: "user", Content: query}},
			oaTools,
			defsByName,
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "erreur : %v\n", err)
			continue
		}
		fmt.Println("\n" + answer)
	}
}

func runConversation(ctx context.Context, apiKey, model string, messages []message, oaTools []openAITool, defs map[string]tools.Definition) (string, error) {
	httpClient := &http.Client{Timeout: 120 * time.Second}

	for {
		reqBody, _ := json.Marshal(map[string]any{
			"model":    model,
			"messages": messages,
			"tools":    oaTools,
		})

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, openRouterURL, bytes.NewReader(reqBody))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("openrouter request: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("openrouter %d: %s", resp.StatusCode, body)
		}

		var result struct {
			Choices []struct {
				Message      message `json:"message"`
				FinishReason string  `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return "", fmt.Errorf("parse response: %w", err)
		}
		if len(result.Choices) == 0 {
			return "", fmt.Errorf("empty choices from OpenRouter")
		}

		choice := result.Choices[0]
		messages = append(messages, choice.Message)

		if choice.FinishReason == "stop" || len(choice.Message.ToolCalls) == 0 {
			return choice.Message.Content, nil
		}

		for _, tc := range choice.Message.ToolCalls {
			def, ok := defs[tc.Function.Name]
			if !ok {
				messages = append(messages, message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    fmt.Sprintf("error: unknown tool %q", tc.Function.Name),
				})
				continue
			}

			var params map[string]any
			if err := json.Unmarshal([]byte(tc.Function.Arguments), &params); err != nil {
				messages = append(messages, message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    fmt.Sprintf("error: invalid arguments: %v", err),
				})
				continue
			}

			toolResult, err := def.Handler(ctx, params)
			content := toolResult
			if err != nil {
				content = "error: " + err.Error()
			}
			messages = append(messages, message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    content,
			})
		}
	}
}

func toOpenAITools(defs []tools.Definition) []openAITool {
	result := make([]openAITool, len(defs))
	for i, d := range defs {
		props := make(map[string]any, len(d.Params))
		required := []string{}
		for _, p := range d.Params {
			props[p.Name] = map[string]string{"type": "string", "description": p.Description}
			if p.Required {
				required = append(required, p.Name)
			}
		}
		schema, _ := json.Marshal(map[string]any{
			"type":       "object",
			"properties": props,
			"required":   required,
		})
		t := openAITool{Type: "function"}
		t.Function.Name = d.Name
		t.Function.Description = d.Description
		t.Function.Parameters = schema
		result[i] = t
	}
	return result
}
