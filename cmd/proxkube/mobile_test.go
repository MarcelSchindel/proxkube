package main

import (
	"encoding/json"
	"testing"
)

func TestMobileJSON(t *testing.T) {
	out := captureStdout(t, func() {
		if err := printMobileJSON("https://proxkube.example.ts.net", "1234", true); err != nil {
			t.Error(err)
		}
	})
	var got struct {
		URL, Code string
		Tailnet   bool
		QR        []string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://proxkube.example.ts.net" || got.Code != "1234" || !got.Tailnet || len(got.QR) < 21 {
		t.Fatalf("%+v", got)
	}
	for i, r := range got.QR {
		if len(r) != len(got.QR) {
			t.Errorf("row %d has %d modules, want %d", i, len(r), len(got.QR))
		}
	}
	if got.QR[0][:8] != "11111110" { // the finder pattern in the corner
		t.Errorf("first row = %s", got.QR[0])
	}
}
