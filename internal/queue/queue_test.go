// 檔案用途：internal/queue 批次網址解析與佇列邏輯單元測試。
// 測試內容：驗證 ExtractURLs 支援註解略過、空白/逗號分隔、未換行相連網址切分與自動去重。
package queue

import (
	"reflect"
	"testing"
)

// TestExtractURLs 驗證多格式混排輸入下的網址擷取與去重結果。
func TestExtractURLs(t *testing.T) {
	raw := `# comment https://ignored.example.com
https://www.youtube.com/watch?v=111 https://www.bilibili.com/video/BV123,
https://x.com/user/status/999https://youtu.be/222
https://www.youtube.com/watch?v=111
`
	got := ExtractURLs(raw)
	want := []string{
		"https://www.youtube.com/watch?v=111",
		"https://www.bilibili.com/video/BV123",
		"https://x.com/user/status/999",
		"https://youtu.be/222",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractURLs() = %v, want %v", got, want)
	}
}
