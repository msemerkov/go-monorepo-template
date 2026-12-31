package status

import (
	"slices"
	"testing"
)

func BenchmarkCloneReport(b *testing.B) {
	report := Report{Healthy: true, Services: []Service{
		{Name: "users", Healthy: true, Version: "v1"},
		{Name: "orders", Healthy: true, Version: "v2"},
	}}
	for b.Loop() {
		clone := cloneReport(report)
		if !clone.Healthy || !slices.Equal(clone.Services, report.Services) || &clone.Services[0] == &report.Services[0] {
			b.Fatal("invalid report copy")
		}
	}
}
