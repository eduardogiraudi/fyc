package ui

import (
	"strings"
	"testing"
)

func TestRenderProviderInfoTemperatureLabel(t *testing.T) {
	for _, temperature := range []string{"0.00", "0.80"} {
		line := stripANSI(RenderProviderInfo("test (model)", temperature, "manual"))
		for _, want := range []string{"[Provider: test (model)]", "[Temp: " + temperature + "]", "[Mode: manual]"} {
			if !strings.Contains(line, want) {
				t.Fatalf("missing %q in %q", want, line)
			}
		}
	}
}

// An omitted temperature has no segment at all: the row must not advertise a
// setting the request does not carry.
func TestRenderProviderInfoWithoutTemperature(t *testing.T) {
	line := stripANSI(RenderProviderInfo("test (model)", "", "manual"))
	if strings.Contains(line, "Temp:") {
		t.Fatalf("omitted temperature still drawn: %q", line)
	}
	if want := "[Provider: test (model)] [Mode: manual]"; line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
	if _, mode, _, ok := SplitModeSegment(RenderProviderInfo("test (model)", "", "manual")); !ok || mode != "manual" {
		t.Fatalf("mode badge lost: %q", mode)
	}
}
