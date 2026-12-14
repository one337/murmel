package settings

import (
	"encoding/xml"
	"os"
	"strconv"
	"testing"
)

// The jitter limits the preferences offer lie within the schema's range,
// which reaches to the largest value that could be saved before.
func TestJitterTargetFramesRange(t *testing.T) {
	raw, err := os.ReadFile(schemaFilePath(t))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Keys []struct {
			Name  string `xml:"name,attr"`
			Range struct {
				Min string `xml:"min,attr"`
				Max string `xml:"max,attr"`
			} `xml:"range"`
		} `xml:"schema>key"`
	}
	if err := xml.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, k := range file.Keys {
		if k.Name != "jitter-target-frames" {
			continue
		}
		if k.Range.Min != strconv.Itoa(JitterTargetFramesMin) || k.Range.Max != "8" {
			t.Errorf("schema range %s–%s, want %d–8", k.Range.Min, k.Range.Max, JitterTargetFramesMin)
		}
		return
	}
	t.Fatal("no jitter-target-frames key in the schema")
}

// A value saved when the setting reached to 80 ms counts as the largest of
// today, not as the default.
func TestLargerJitterValueIsLimited(t *testing.T) {
	for name, s := range map[string]Base{"memory": NewMemory(), "gsettings": ensureGSettings(t)} {
		for saved, want := range map[int]int{1: 1, 3: 3, 5: 5, 6: 5, 8: 5} {
			s.SetJitterTargetFrames(saved)
			if got := s.JitterTargetFrames(); got != want {
				t.Errorf("%s: saved %d, read %d, want %d", name, saved, got, want)
			}
		}
		s.Reset("jitter-target-frames")
	}
}
