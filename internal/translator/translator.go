// 檔案用途：影片標題、說明與標籤的自動語文翻譯模組（支援 Google 免費翻譯 + Google Gemini AI 雙引擎）。
// 運作方式：
//   - 僅使用 Go 標準庫（net/http、net/url、encoding/json），不引入任何第三方大型套件，
//     整體執行檔體積僅增加約 30 KB。
//   - 引擎 1（"google"）：呼叫免 Key 的 Google 免費翻譯端點（client=gtx），超長說明會自動依換行分段
//     翻譯再重組，避免超過 URL 長度限制。
//   - 引擎 2（"gemini"）：呼叫 Google Gemini REST API，透過 JSON Structured Output 一次翻譯標題、說明
//     與標籤，能保留網址、Emoji 與時間軸，並讓語句更貼近目標語系的自然表達；若 Gemini Key 未填或呼叫失敗，
//     自動降級使用 Google 免費翻譯確保任務不中斷。
package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 可於測試時覆寫的端點基底網址。
var (
	googleEndpointBase = "https://translate.googleapis.com/translate_a/single"
	geminiEndpointBase = "https://generativelanguage.googleapis.com/v1beta/models"
)

// Config 定義翻譯引擎與範圍設定。
type Config struct {
	Provider     string // "google"（預設免 Key）或 "gemini"
	TargetLang   string // 目標語系代碼，例如 "zh-TW"、"zh-CN"、"en"、"ja"、"ko"
	Scope        string // "title"（僅標題）、"title_desc"（標題+說明）、"all"（標題+說明+標籤）
	KeepOriginal bool   // 是否於譯文後方保留原文
	GeminiAPIKey string // Gemini API Key（僅 Provider == "gemini" 時需要）
	GeminiModel  string // Gemini 模型名稱（預設 gemini-2.5-flash）
}

// Metadata 封裝待翻譯與翻譯完成後的影片中繼資料。
type Metadata struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

// langDisplayName 將語系代碼轉換為給 Gemini 提示詞使用的明確語言名稱。
func langDisplayName(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "zh-tw":
		return "Traditional Chinese (Taiwan, 繁體中文)"
	case "zh-cn":
		return "Simplified Chinese (简体中文)"
	case "en":
		return "English"
	case "ja":
		return "Japanese (日本語)"
	case "ko":
		return "Korean (한국어)"
	case "es":
		return "Spanish"
	case "fr":
		return "French"
	case "de":
		return "German"
	case "vi":
		return "Vietnamese"
	case "th":
		return "Thai"
	default:
		return code
	}
}

// TranslateMetadata 依據 Config 設定翻譯影片標題、說明與（選配）標籤，回傳翻譯結果與實際使用的引擎名稱。
func TranslateMetadata(ctx context.Context, in Metadata, cfg Config, onLog func(string)) (Metadata, string, error) {
	lang := strings.TrimSpace(cfg.TargetLang)
	if lang == "" {
		return in, "", nil
	}

	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "google"
	}
	scope := strings.ToLower(strings.TrimSpace(cfg.Scope))
	if scope == "" {
		scope = "title_desc"
	}

	needDesc := scope == "title_desc" || scope == "all"
	needTags := scope == "all"

	work := Metadata{Title: strings.TrimSpace(in.Title)}
	if needDesc {
		work.Description = strings.TrimSpace(in.Description)
	}
	if needTags {
		work.Tags = in.Tags
	}

	var (
		out      Metadata
		used     string
		err      error
		fallback bool
	)

	if provider == "gemini" {
		if strings.TrimSpace(cfg.GeminiAPIKey) == "" {
			if onLog != nil {
				onLog("[翻譯] 尚未設定 Gemini API Key，自動改用 Google 免費翻譯...")
			}
			fallback = true
		} else {
			out, err = translateWithGemini(ctx, work, lang, cfg.GeminiAPIKey, cfg.GeminiModel)
			if err != nil {
				if onLog != nil {
					onLog(fmt.Sprintf("[翻譯] Gemini 呼叫失敗（%v），自動改用 Google 免費翻譯...", err))
				}
				fallback = true
			} else {
				used = "gemini"
			}
		}
	}

	if provider != "gemini" || fallback {
		out, err = translateMetadataGoogle(ctx, work, lang)
		if err != nil {
			return in, "", err
		}
		used = "google"
	}

	result := in
	if strings.TrimSpace(out.Title) != "" {
		result.Title = formatKeepOriginalTitle(strings.TrimSpace(out.Title), strings.TrimSpace(in.Title), cfg.KeepOriginal)
	}
	if needDesc && strings.TrimSpace(out.Description) != "" {
		result.Description = formatKeepOriginalDesc(strings.TrimSpace(out.Description), strings.TrimSpace(in.Description), cfg.KeepOriginal)
	}
	if needTags && len(out.Tags) > 0 {
		result.Tags = out.Tags
	}
	return result, used, nil
}

// TranslateText 翻譯單段文字（供「設定」頁面的測試翻譯按鈕與單元測試使用）。
func TranslateText(ctx context.Context, text, targetLang, provider, geminiKey, geminiModel string) (string, string, error) {
	if strings.TrimSpace(text) == "" {
		return "", "", fmt.Errorf("請輸入要測試翻譯的文字")
	}
	if strings.TrimSpace(targetLang) == "" {
		targetLang = "zh-TW"
	}
	if strings.ToLower(strings.TrimSpace(provider)) == "gemini" {
		if strings.TrimSpace(geminiKey) == "" {
			return "", "", fmt.Errorf("使用 Gemini 翻譯前請先填入 Gemini API Key")
		}
		res, err := translateWithGemini(ctx, Metadata{Title: text}, targetLang, geminiKey, geminiModel)
		if err != nil {
			return "", "", err
		}
		return res.Title, "gemini", nil
	}
	translated, err := translateGoogleLongText(ctx, text, targetLang)
	if err != nil {
		return "", "", err
	}
	return translated, "google", nil
}

// formatKeepOriginalTitle 在啟用 KeepOriginal 且譯文與原文不同時，以 `譯文 | 原文` 格式組合並控制於 YouTube 100 字元上限內。
func formatKeepOriginalTitle(translated, original string, keep bool) string {
	if !keep || original == "" || strings.EqualFold(translated, original) {
		return truncateRunes(translated, 100)
	}
	combined := translated + " | " + original
	return truncateRunes(combined, 100)
}

// formatKeepOriginalDesc 在啟用 KeepOriginal 且譯文與原文不同時，於譯文下方附註原始說明（總長上限 5000 字元）。
func formatKeepOriginalDesc(translated, original string, keep bool) string {
	if !keep || original == "" || strings.EqualFold(translated, original) {
		return truncateRunes(translated, 5000)
	}
	combined := translated + "\n\n---\n" + original
	return truncateRunes(combined, 5000)
}

// truncateRunes 依 Unicode 字元數安全截斷字串，避免切斷中文字位元組。
func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// --- 引擎 1：Google 免費翻譯（免 API Key）---

// translateMetadataGoogle 使用 Google 免費端點依序翻譯標題、說明與標籤。
func translateMetadataGoogle(ctx context.Context, in Metadata, targetLang string) (Metadata, error) {
	var out Metadata
	if in.Title != "" {
		t, err := translateGoogleLongText(ctx, in.Title, targetLang)
		if err != nil {
			return out, err
		}
		out.Title = t
	}
	if in.Description != "" {
		d, err := translateGoogleLongText(ctx, in.Description, targetLang)
		if err != nil {
			return out, err
		}
		out.Description = d
	}
	if len(in.Tags) > 0 {
		// 以換行合併後一次送譯，大幅減少請求次數
		joined := strings.Join(in.Tags, "\n")
		translatedBlock, err := translateGoogleLongText(ctx, joined, targetLang)
		if err != nil {
			return out, err
		}
		for _, line := range strings.Split(translatedBlock, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				out.Tags = append(out.Tags, t)
			}
		}
	}
	return out, nil
}

// splitChunks 將長文字依換行切分成不超過 maxRunes 字元的段落，避免超過 GET 查詢字串長度限制。
func splitChunks(text string, maxRunes int) []string {
	if len([]rune(text)) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	var cur strings.Builder
	curLen := 0
	for _, line := range strings.Split(text, "\n") {
		lLen := len([]rune(line))
		if curLen > 0 && curLen+lLen+1 > maxRunes {
			chunks = append(chunks, cur.String())
			cur.Reset()
			curLen = 0
		}
		if lLen > maxRunes {
			if curLen > 0 {
				chunks = append(chunks, cur.String())
				cur.Reset()
				curLen = 0
			}
			r := []rune(line)
			for i := 0; i < len(r); i += maxRunes {
				end := i + maxRunes
				if end > len(r) {
					end = len(r)
				}
				chunks = append(chunks, string(r[i:end]))
			}
			continue
		}
		if curLen > 0 {
			cur.WriteByte('\n')
			curLen++
		}
		cur.WriteString(line)
		curLen += lLen
	}
	if curLen > 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

// translateGoogleLongText 分段呼叫 Google 免費翻譯端點並將結果以換行重新組合。
func translateGoogleLongText(ctx context.Context, text, targetLang string) (string, error) {
	chunks := splitChunks(text, 1500)
	var parts []string
	for i, ch := range chunks {
		if i > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
		tr, err := translateGoogleChunk(ctx, ch, targetLang)
		if err != nil {
			return "", err
		}
		parts = append(parts, tr)
	}
	return strings.Join(parts, "\n"), nil
}

// translateGoogleChunk 呼叫單次 Google Translate GTX 免費端點並解析回傳的巢狀 JSON 陣列。
func translateGoogleChunk(ctx context.Context, text, targetLang string) (string, error) {
	q := url.Values{}
	q.Set("client", "gtx")
	q.Set("sl", "auto")
	q.Set("tl", targetLang)
	q.Set("dt", "t")
	q.Set("q", text)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleEndpointBase+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Google 翻譯連線失敗：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google 翻譯回傳 HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}

	// 回傳格式為 [[[譯文片段, 原文片段, ...], ...], ...]
	var outer []any
	if err := json.Unmarshal(raw, &outer); err != nil || len(outer) == 0 {
		return "", fmt.Errorf("Google 翻譯回傳格式異常")
	}
	sentences, ok := outer[0].([]any)
	if !ok {
		return "", fmt.Errorf("Google 翻譯缺少譯文區段")
	}
	var sb strings.Builder
	for _, s := range sentences {
		pair, ok := s.([]any)
		if !ok || len(pair) == 0 {
			continue
		}
		if seg, ok := pair[0].(string); ok {
			sb.WriteString(seg)
		}
	}
	return sb.String(), nil
}

// --- 引擎 2：Google Gemini AI（結構化 JSON 高品質翻譯）---

// translateWithGemini 呼叫 Gemini REST API，以 JSON 模式一次翻譯標題、說明與標籤，
// 保持自然語氣並保留 URL、Emoji 與時間軸。
func translateWithGemini(ctx context.Context, in Metadata, targetLang, apiKey, model string) (Metadata, error) {
	if strings.TrimSpace(model) == "" {
		model = "gemini-2.5-flash"
	}
	inJSON, err := json.Marshal(in)
	if err != nil {
		return Metadata{}, err
	}

	prompt := fmt.Sprintf(
		"Translate the YouTube video metadata in the following JSON into %s.\n"+
			"Rules:\n"+
			"1. Return ONLY valid JSON with exact keys: \"title\" (string), \"description\" (string), \"tags\" (array of strings).\n"+
			"2. Keep URLs, timestamps (e.g. 01:23), emojis, and brand/channel names intact.\n"+
			"3. Keep \"title\" natural and under 100 characters.\n"+
			"4. If an input field is empty, return it as empty.\n\n"+
			"Input JSON:\n%s",
		langDisplayName(targetLang),
		string(inJSON),
	)

	reqBody := map[string]any{
		"contents": []map[string]any{
			{
				"parts": []map[string]string{
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.2,
			"responseMimeType": "application/json",
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return Metadata{}, err
	}

	endpoint := fmt.Sprintf("%s/%s:generateContent", geminiEndpointBase, url.PathEscape(model))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return Metadata{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", strings.TrimSpace(apiKey))

	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Metadata{}, fmt.Errorf("Gemini 連線失敗：%w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Metadata{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Metadata{}, fmt.Errorf("Gemini API HTTP %d：%s", resp.StatusCode, truncateRunes(strings.TrimSpace(string(raw)), 220))
	}

	var apiResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &apiResp); err != nil {
		return Metadata{}, fmt.Errorf("解析 Gemini 回應失敗：%w", err)
	}
	if len(apiResp.Candidates) == 0 || len(apiResp.Candidates[0].Content.Parts) == 0 {
		return Metadata{}, fmt.Errorf("Gemini 未回傳譯文內容")
	}

	txt := strings.TrimSpace(apiResp.Candidates[0].Content.Parts[0].Text)
	// 防呆：去除可能殘留的 ```json ... ``` 圍欄
	txt = strings.TrimPrefix(txt, "```json")
	txt = strings.TrimPrefix(txt, "```")
	txt = strings.TrimSuffix(txt, "```")
	txt = strings.TrimSpace(txt)

	var out Metadata
	if err := json.Unmarshal([]byte(txt), &out); err != nil {
		return Metadata{}, fmt.Errorf("解析 Gemini JSON 譯文失敗：%w", err)
	}
	return out, nil
}
