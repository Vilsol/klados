package source_test

import (
	"bytes"
	"os"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime/source"
)

// BenchmarkDecodeList measures the serial part of a streamed list: decoding
// one 7.3 KB pod (the synthetic shape of section 20, managedFields included)
// out of a 10,000-item list body.
func BenchmarkDecodeList(b *testing.B) {
	pod, err := os.ReadFile("testdata/pod.json")
	if err != nil {
		b.Fatal(err)
	}
	const items = 10_000
	var body bytes.Buffer
	body.WriteString(`{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[`)
	for i := range items {
		if i > 0 {
			body.WriteByte(',')
		}
		body.Write(pod)
	}
	body.WriteString(`]}`)
	raw := body.Bytes()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for range b.N {
		n := 0
		if _, err := source.DecodeList(bytes.NewReader(raw), "", "", func(*unstructured.Unstructured) { n++ }); err != nil || n != items {
			b.Fatal(err, n)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*items), "µs/object")
}

// BenchmarkUnmarshalUnstructured is client-go's decode of the same pod, for
// comparison (what a watch event costs).
func BenchmarkUnmarshalUnstructured(b *testing.B) {
	pod, err := os.ReadFile("testdata/pod.json")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(pod)))
	for range b.N {
		var u unstructured.Unstructured
		if err := u.UnmarshalJSON(pod); err != nil {
			b.Fatal(err)
		}
	}
}
