package main

import (
	"encoding/json"
	"testing"
)

func TestGoalsAndCalendarSteps(t *testing.T) {
	request, login := testAPI(t)
	owner := login("goal-owner@example.test")
	other := login("goal-other@example.test")
	const goal = "/api/goals/goal-1"
	const steps = goal + "/steps"
	const calendar = "/api/goal-steps?from=2026-12-01&to=2026-12-31"
	request("GET", calendar, "", nil, "", 401)
	request("GET", "/api/goal-steps?from=2026-12-31&to=2026-12-01", "", owner, "", 400)
	request("POST", "/api/goals", `{"id":"invalid","title":"План","steps":[{"text":"Шаг","date":"2026-02-30"}]}`, owner, "", 400)
	request("GET", "/api/goals/invalid", "", owner, "", 404)
	request("POST", "/api/goals", `{"id":"goal-1","title":"План","mode":"number","target":0,"steps":[
		{"id":"dated","text":"С датой","date":"2026-12-01","milestone":false},
		{"id":"undated","text":"Без даты"}
	]}`, owner, "", 201)
	request("POST", steps, `{"id":"last","text":"Конец месяца","date":"2026-12-31"}`, owner, "", 201)
	request("POST", steps, `{"id":"outside","text":"Следующий месяц","date":"2027-01-01"}`, owner, "", 201)
	request("POST", steps, `{"id":"foreign","text":"Чужой шаг"}`, other, "", 404)
	request("GET", goal, "", other, "", 404)
	foreignCalendar := request("GET", calendar, "", other, "", 200)
	if foreignCalendar.Body.String() != "[]\n" {
		t.Fatal("calendar leaked another user's steps")
	}
	request("PUT", goal, `{"title":"Новый план","date":"2027-01-01"}`, owner, `"1"`, 200)
	request("PUT", steps+"/dated", `{"text":"С датой","date":"2026-12-01","done":true,"doneAt":"2026-12-02","milestone":false}`, owner, `"1"`, 200)
	request("PUT", steps+"/dated", `{"text":"Старая правка"}`, owner, `"1"`, 412)
	request("DELETE", steps+"/dated", "", other, `"2"`, 404)

	res := request("GET", calendar, "", owner, "", 200)
	var entries []struct {
		Goal struct{ ID, Title string }
		Step struct {
			goalStepInput
			Version int64
		}
	}
	if err := json.Unmarshal(res.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Goal.ID != "goal-1" || entries[0].Goal.Title != "Новый план" ||
		entries[0].Step.ID != "dated" || !entries[0].Step.Done || entries[0].Step.DoneAt != "2026-12-02" ||
		entries[0].Step.Milestone == nil || *entries[0].Step.Milestone || entries[0].Step.Version != 2 ||
		entries[1].Step.ID != "last" {
		t.Fatalf("unexpected calendar data: %s", res.Body)
	}
	request("PUT", steps+"/last", `{"text":"Конец месяца","date":""}`, owner, `"1"`, 200)
	request("DELETE", steps+"/dated", "", owner, `"2"`, 204)
	empty := request("GET", calendar, "", owner, "", 200)
	if empty.Body.String() != "[]\n" {
		t.Fatalf("deleted or unscheduled step remained on calendar: %s", empty.Body)
	}
	request("DELETE", goal, "", owner, `"1"`, 412)
	request("DELETE", goal, "", owner, `"2"`, 204)
	request("GET", goal, "", owner, "", 404)
	all := request("GET", "/api/goals", "", owner, "", 200)
	if all.Body.String() != "[]\n" {
		t.Fatalf("deleted goal remained in list: %s", all.Body)
	}
}
