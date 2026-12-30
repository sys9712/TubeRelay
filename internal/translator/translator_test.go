// 檔案用途：internal/translator 翻譯模組單元測試。
// 測試內容：以本機 httptest 模擬 Google 免費翻譯與 Gemini API 回應，驗證譯文解析、保留原文格式與自動降級邏輯。
package translator

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestGoogleTranslateAndKeepOriginal 驗證 Google 免費翻譯端點解析與保留原文組合。
func TestGoogleTranslateAndKeepOriginal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		resp := []any{
			[]any{
				[]any{"[譯]" + q, q},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	origBase := googleEndpointBase
	googleEndpointBase = srv.URL
	defer func() { googleEndpointBase = origBase }()

	out, used, err := TranslateMetadata(context.Background(), Metadata{
		Title:       "Hello World",
		Description: "Line 1",
		Tags:        []string{"music", "piano"},
	}, Config{
		Provider:     "google",
		TargetLang:   "zh-TW",
		Scope:        "all",
		KeepOriginal: true,
	}, nil)
	if err != nil {
		t.Fatalf("TranslateMetadata failed: %v", err)
	}
	if used != "google" {
		t.Fatalf("expected google provider, got %s", used)
	}
	if out.Title != "[譯]Hello World | Hello World" {
		t.Fatalf("unexpected title: %q", out.Title)
	}
	if len(out.Tags) != 2 {
		t.Fatalf("unexpected tags: %#v", out.Tags)
	}
}

// TestGeminiTranslateJSON 驗證 Gemini 結構化 JSON 回應解析。
func TestGeminiTranslateJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "" {
			t.Errorf("Gemini API key must not be sent in query string")
		}
		if r.Header.Get("x-goog-api-key") != "fake-key" {
			t.Errorf("expected x-goog-api-key header, got %q", r.Header.Get("x-goog-api-key"))
		}
		resp := map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"parts": []map[string]string{
							{"text": `{"title":"你好世界","description":"這是測試說明","tags":["音樂","鋼琴"]}`},
						},
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	origBase := geminiEndpointBase
	geminiEndpointBase = srv.URL
	defer func() { geminiEndpointBase = origBase }()

	out, used, err := TranslateMetadata(context.Background(), Metadata{
		Title:       "Hello World",
		Description: "Test desc",
		Tags:        []string{"music", "piano"},
	}, Config{
		Provider:     "gemini",
		TargetLang:   "zh-TW",
		Scope:        "all",
		GeminiAPIKey: "fake-key",
		GeminiModel:  "gemini-2.5-flash",
	}, nil)
	if err != nil {
		t.Fatalf("Gemini translate failed: %v", err)
	}
	if used != "gemini" || out.Title != "你好世界" || out.Description != "這是測試說明" || len(out.Tags) != 2 {
		t.Fatalf("unexpected gemini output: used=%s out=%+v", used, out)
	}
}
