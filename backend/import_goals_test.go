package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const backupWithGoals = `{"format":"jospat-backup","version":1,"data":{"events":[],"tasks":[],"goals":[
	{"id":"current","title":"Newer goal","mode":"number","target":8,"measurements":[{"id":"measure-1","date":"2026-12-01","value":0}],
	 "steps":[{"id":"first","text":"First in plan","date":"2026-12-24","done":true,"doneAt":"2026-12-02","milestone":false},
	          {"id":"second","text":"Second in plan","date":"2026-12-02","done":false}]},
	{"id":"older","title":"Older goal","steps":[{"id":"first","text":"Unscheduled","done":false}]}
]}}`

func TestImportGoalsAndSteps(t *testing.T) {
	request, login := testAPI(t)
	owner := login("goal-import@example.test")
	other := login("goal-import-other@example.test")
	const route = "/api/import/jospat"
	broken := strings.Replace(backupWithGoals, `"done":true,"doneAt":"2026-12-02"`, `"done":true,"doneAt":"2026-02-30"`, 1)
	request("POST", route, strings.Replace(broken, `"events":[]`, `"events":[{"id":"atomic","name":"Event","date":"2026-12-02","time":"12:00"}]`, 1), owner, "", 422)
	request("GET", "/api/goals/current", "", owner, "", 404)
	if response := request("GET", "/api/events", "", owner, "", 200); response.Body.String() != "[]\n" {
		t.Fatalf("failed goal import saved an event: %s", response.Body)
	}
	importCounts := func(file string, wantGoals, wantSteps importCount) {
		t.Helper()
		response := request("POST", route, file, owner, "", 200)
		var result importResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Goals != wantGoals || result.GoalSteps != wantSteps {
			t.Fatalf("unexpected import counts: %s (%v)", response.Body, err)
		}
	}
	importCounts(backupWithGoals, importCount{Created: 2}, importCount{Created: 3})
	response := request("GET", "/api/goals", "", owner, "", 200)
	var goals []struct {
		ID    string
		Steps []goalStepInput
	}
	if err := json.Unmarshal(response.Body.Bytes(), &goals); err != nil || len(goals) != 2 ||
		goals[0].ID != "current" || goals[1].ID != "older" || len(goals[0].Steps) != 2 ||
		goals[0].Steps[0].ID != "first" || goals[0].Steps[1].ID != "second" ||
		!goals[0].Steps[0].Done || goals[0].Steps[0].DoneAt != "2026-12-02" ||
		goals[0].Steps[0].Date != "2026-12-24" || goals[0].Steps[0].Milestone == nil || *goals[0].Steps[0].Milestone {
		t.Fatalf("unexpected imported goals: %s (%v)", response.Body, err)
	}
	request("PUT", "/api/goals/current", `{"title":"Edited goal"}`, owner, `"1"`, 200)
	request("PUT", "/api/goals/current/steps/second", `{"text":"Edited step","date":"2026-12-02","done":true}`, owner, `"1"`, 200)
	importCounts(backupWithGoals, importCount{Skipped: 2}, importCount{Skipped: 3})
	const calendar = "/api/goal-steps?from=2026-12-02&to=2026-12-02"
	response = request("GET", calendar, "", owner, "", 200)
	var entries []json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &entries); err != nil || len(entries) != 1 ||
		!strings.Contains(response.Body.String(), "Edited goal") || !strings.Contains(response.Body.String(), "Edited step") {
		t.Fatalf("calendar lost server edits or contains duplicates: %s (%v)", response.Body, err)
	}
	response = request("GET", "/api/goals/current", "", owner, "", 200)
	if !strings.Contains(response.Body.String(), "measure-1") {
		t.Fatalf("goal edit discarded imported measurement history: %s", response.Body)
	}
	if response := request("GET", calendar, "", other, "", 200); response.Body.String() != "[]\n" {
		t.Fatal("imported goal step leaked across accounts")
	}
	request("DELETE", "/api/goals/current/steps/first", "", owner, `"1"`, 204)
	request("DELETE", "/api/goals/older", "", owner, `"1"`, 204)
	importCounts(backupWithGoals, importCount{Skipped: 2}, importCount{Skipped: 3})
	request("GET", "/api/goals/older", "", owner, "", 404)
	newCopy := strings.Replace(backupWithGoals, `"id":"first","text":"First in plan"`, `"id":"added","text":"New step from another backup"`, 1)
	importCounts(newCopy, importCount{Skipped: 2}, importCount{Created: 1, Skipped: 2})
	response = request("GET", "/api/goals/current", "", owner, "", 200)
	if strings.Contains(response.Body.String(), "First in plan") || !strings.Contains(response.Body.String(), "New step from another backup") {
		t.Fatalf("unexpected merge of new and deleted steps: %s", response.Body)
	}
}
