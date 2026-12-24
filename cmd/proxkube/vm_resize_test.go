package main

import "testing"

func TestParseVMResizeArgs(t *testing.T) {
	a, err := parseVMResizeArgs([]string{"vm-resize", "test-cp-1", "--memory", "5120", "--cores", "4"})
	if err != nil || a.Name != "test-cp-1" || a.MemoryMB != 5120 || a.Cores != 4 {
		t.Fatalf("got %+v, %v", a, err)
	}
	for _, bad := range [][]string{
		{"vm-resize"},
		{"vm-resize", "x"},
		{"vm-resize", "x", "--memory", "512"},
		{"vm-resize", "x", "--cores", "99"},
	} {
		if _, err := parseVMResizeArgs(bad); err == nil {
			t.Errorf("%v should be rejected", bad)
		}
	}
}
