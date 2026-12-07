package service

import (
	"strings"
	"testing"
)

var benchmarkOpenAIContentSessionSeed string
var benchmarkOpenAICurrentSessionHash, benchmarkOpenAILegacySessionHash string

func BenchmarkOpenAISessionHashLargeContext(b *testing.B) {
	for _, size := range []struct {
		name  string
		bytes int
	}{
		{"1MiB", 1 << 20},
		{"8MiB", 8 << 20},
	} {
		body := []byte(`{"model":"gpt-6.2-astra","tools":[{"type":"function","name":"lookup"}],"input":[{"role":"user","content":[{"type":"input_text","text":"analyze"},{"type":"input_image","image_url":"data:image/jpeg;base64,` + strings.Repeat("A", size.bytes) + `"}]}]}`)
		b.Run(size.name+"/legacy", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				benchmarkOpenAICurrentSessionHash, benchmarkOpenAILegacySessionHash = deriveOpenAISessionHashes(legacyOpenAIContentSessionSeed(body))
			}
		})
		b.Run(size.name+"/streaming", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				benchmarkOpenAICurrentSessionHash, benchmarkOpenAILegacySessionHash = deriveOpenAIBodySessionHashes(body, false)
			}
		})
	}
}

func BenchmarkDeriveOpenAIContentSessionSeedLargeBody(b *testing.B) {
	largeHistory := strings.Repeat("payload", 1<<17)
	tests := []struct {
		name string
		body []byte
	}{
		{name: "ChatCompletions", body: []byte(`{"model":"gpt-5.4","tools":[{"type":"function","function":{"name":"lookup"}}],"messages":[{"role":"system","content":"Be concise."},{"role":"user","content":"Hello"},{"role":"assistant","content":"` + largeHistory + `"},{"role":"user","content":"Follow-up"}]}`)},
		{name: "Responses", body: []byte(`{"model":"gpt-5.4","instructions":"Be concise.","tools":[{"type":"function","name":"lookup"}],"input":[{"role":"system","content":"System prompt"},{"role":"user","content":"Hello"},{"role":"assistant","content":"` + largeHistory + `"}]}`)},
	}

	for _, test := range tests {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(test.body)))
			for range b.N {
				benchmarkOpenAIContentSessionSeed = deriveOpenAIContentSessionSeed(test.body)
			}
		})
	}
}
