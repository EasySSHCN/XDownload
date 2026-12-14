package persist

// persist_header_test.go —— R-20261207-009：TaskRow.Headers 字段
// 新档回环 + 旧档（无 headers 字段）零行为验收。

import (
	"encoding/json"
	"strings"
	"testing"
)

// 新档回环：带 headers 的 TaskRow 序列化 → 反序列化逐键一致。
func TestTaskRowHeadersRoundTrip(t *testing.T) {
	row := &TaskRow{
		ID:      "t1",
		URIs:    `["http://example.com/f.bin"]`,
		State:   "paused",
		Headers: map[string]string{"User-Agent": "UA/1", "Referer": "https://r/", "X-Key": "v"},
	}
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"headers":{"Referer":"https://r/","User-Agent":"UA/1","X-Key":"v"}`; !strings.Contains(string(b), want) {
		t.Fatalf("serialized json missing headers field:\n%s", b)
	}
	var back TaskRow
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Headers) != 3 {
		t.Fatalf("round-trip Headers = %v", back.Headers)
	}
	if back.Headers["User-Agent"] != "UA/1" || back.Headers["Referer"] != "https://r/" || back.Headers["X-Key"] != "v" {
		t.Fatalf("round-trip Headers mismatch: %v", back.Headers)
	}
}

// 旧档零行为：无 headers 字段的历史行反序列化 → Headers nil（续传不带自定义头）。
func TestTaskRowLegacyJSONWithoutHeaders(t *testing.T) {
	var row TaskRow
	legacy := `{"id":"old","uris":"[\"http://x/f\"]","state":"done","dir":"d","out":"f","total":1,"done":1}`
	if err := json.Unmarshal([]byte(legacy), &row); err != nil {
		t.Fatal(err)
	}
	if row.Headers != nil {
		t.Fatalf("legacy row Headers = %v, want nil", row.Headers)
	}
}

// omitempty 验证：Headers 为 nil 的行落盘不产生 headers 键（与旧版 tasks.json 字节形态兼容）。
func TestTaskRowNilHeadersOmitted(t *testing.T) {
	b, err := json.Marshal(&TaskRow{ID: "t2", URIs: "[]", State: "paused"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "headers") {
		t.Fatalf("nil Headers must be omitted, got %s", b)
	}
}
