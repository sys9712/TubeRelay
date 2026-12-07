package queue

import (
	"reflect"
	"testing"
)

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
