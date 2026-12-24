package main

import "testing"

func TestLatestCompletedBackup(t *testing.T) {
	raw := `{"items":[
	 {"metadata":{"name":"old"},"status":{"phase":"Completed","completionTimestamp":"2026-10-01T03:00:00Z"}},
	 {"metadata":{"name":"failed"},"status":{"phase":"Failed","completionTimestamp":"2026-10-21T03:00:00Z"}},
	 {"metadata":{"name":"new"},"status":{"phase":"Completed","completionTimestamp":"2026-10-20T03:00:00Z"}}]}`
	got, err := latestCompletedBackup(raw)
	if err != nil || got != "new" {
		t.Fatalf("want newest completed backup 'new', got %q, %v", got, err)
	}
	if _, err := latestCompletedBackup(`{"items":[]}`); err == nil {
		t.Error("expected error without completed backups")
	}
}
