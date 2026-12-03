package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestJournalAPIAndImport(t *testing.T) {
	request, login := testAPI(t)
	owner, other := login("journal-owner@example.test"), login("journal-other@example.test")
	const day = "/api/journal/2026-12-02"
	const second = "/api/journal/2026-12-03"
	const list = "/api/journal?from=2026-12-02&to=2026-12-03"
	const file = `{"format":"jospat-backup","version":1,"data":{"events":[],"tasks":[],"journal":{
		"2026-12-02":{"sleep":8.5,"energy":0,"mood":"🙂","lesson":"Lesson","gratitude":"Gratitude",
		"thoughts":"Imported text","win":"Small win","closedAt":"2026-12-02T14:00:00Z"},
		"2026-12-03":{"sleep":"","thoughts":"Old format"}
	}}}`
	request("GET", list, "", nil, "", 401)
	request("GET", "/api/journal?from=2026-12-02", "", owner, "", 400)
	request("PUT", "/api/journal/2026-02-30", "{}", owner, "*", 400)
	request("PUT", day, `{"sleep":25}`, owner, "*", 400)
	request("PUT", day, `{"thoughts":"Missing version"}`, owner, "", 428)
	request("POST", "/api/import/jospat", strings.Replace(file, `"energy":0`, `"energy":6`, 1), owner, "", 422)
	request("POST", "/api/import/jospat", strings.Replace(file, `{"sleep":"","thoughts":"Old format"}`, "null", 1), owner, "", 422)
	request("GET", day, "", owner, "", 404)

	importFile := func(expected importCount) {
		t.Helper()
		response := request("POST", "/api/import/jospat", file, owner, "", 200)
		var result importResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Journal != expected {
			t.Fatalf("unexpected import counts: %s (%v)", response.Body, err)
		}
	}
	importFile(importCount{Created: 2})
	response := request("GET", day, "", owner, "", 200)
	var entry struct {
		journalDetails
		Version int64
	}
	if err := json.Unmarshal(response.Body.Bytes(), &entry); err != nil || entry.Sleep == nil || *entry.Sleep != 8.5 ||
		entry.Energy == nil || *entry.Energy != 0 || entry.ClosedAt != "2026-12-02T14:00:00Z" {
		t.Fatalf("journal values were lost: %s (%v)", response.Body, err)
	}
	initialVersion := strconv.Quote(strconv.FormatInt(entry.Version, 10))
	if response := request("GET", second, "", owner, "", 200); strings.Contains(response.Body.String(), `"sleep"`) {
		t.Fatal("an empty legacy sleep value should remain unset")
	}
	request("PUT", day, `{"thoughts":"Existing day"}`, owner, "*", 412)
	updated := request("PUT", day, `{"thoughts":"Server edit","sleep":null}`, owner, initialVersion, 200)
	var saved struct{ Version int64 }
	if err := json.Unmarshal(updated.Body.Bytes(), &saved); err != nil || saved.Version <= entry.Version {
		t.Fatalf("invalid version after journal update: %s (%v)", updated.Body, err)
	}
	savedVersion := strconv.Quote(strconv.FormatInt(saved.Version, 10))
	request("PUT", day, `{"thoughts":"Stale edit"}`, owner, initialVersion, 412)
	request("GET", day, "", other, "", 404)
	request("PUT", day, `{"thoughts":"Independent account"}`, other, "*", 201)
	request("PUT", "/api/journal/2026-12-01", `{"thoughts":"Outside range"}`, owner, "*", 201)
	importFile(importCount{Skipped: 2})
	response = request("GET", list, "", owner, "", 200)
	var entries []struct {
		Date, Thoughts string
		Version        int64
	}
	if err := json.Unmarshal(response.Body.Bytes(), &entries); err != nil || len(entries) != 2 ||
		entries[0].Date != "2026-12-02" || entries[0].Thoughts != "Server edit" || entries[0].Version != saved.Version ||
		entries[1].Date != "2026-12-03" {
		t.Fatalf("invalid journal range or server edit lost: %s (%v)", response.Body, err)
	}
	request("DELETE", day, "", owner, initialVersion, 412)
	request("DELETE", day, "", owner, savedVersion, 204)
	importFile(importCount{Skipped: 2})
	request("GET", day, "", owner, "", 404)
	request("PUT", day, `{"thoughts":"Recreated day"}`, owner, "*", 201)
	request("PUT", day, `{"thoughts":"Stale edit after recreation"}`, owner, savedVersion, 412)
	request("GET", day, "", other, "", 200)
}
