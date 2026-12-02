package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const habitBackup = `{"format":"jospat-backup","version":1,"data":{"events":[],"tasks":[],"habits":[
	{"id":"sample-0","name":"Reading","days":[3,2,0],"created":"2026-12-01","color":"#bbf029",
	 "trigger":"After lunch","description":"Read a chapter","done":["2026-12-02","2026-12-02"],"paused":["2026-12-03"]}
],"goals":[
	{"id":"habit-goal","title":"Read more","habitIds":["sample-0","another"],"steps":[]},
	{"id":"legacy-goal","title":"Legacy link","habitId":"sample-0","steps":[]}
]}}`

func TestHabitsAndBackupLinks(t *testing.T) {
	request, login := testAPI(t)
	owner := login("habit-owner@example.test")
	other := login("habit-other@example.test")
	const habit = "/api/habits/sample-0"
	const backup = "/api/import/jospat"
	request("GET", "/api/habits", "", nil, "", 401)
	request("POST", "/api/habits", `{"id":"new","name":"New habit","days":[1,2]}`, owner, "", 201)
	request("POST", "/api/habits", `{"name":"Bad schedule","days":[7]}`, owner, "", 400)
	request("POST", backup, strings.Replace(habitBackup, "2026-12-03", "2026-02-30", 1), owner, "", 422)
	request("GET", "/api/goals/habit-goal", "", owner, "", 404)

	importHabits := func(want importCount) {
		t.Helper()
		response := request("POST", backup, habitBackup, owner, "", 200)
		var result importResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Habits != want {
			t.Fatalf("unexpected habits import counts: %s (%v)", response.Body, err)
		}
	}
	importHabits(importCount{Created: 1})
	getHabit := func() backupHabit {
		t.Helper()
		response := request("GET", habit, "", owner, "", 200)
		var result backupHabit
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	initial := getHabit()
	if initial.ID != "sample-0" || !slices.Equal(initial.Days, []int16{0, 2, 3}) ||
		!slices.Equal(initial.Done, []string{"2026-12-02"}) || !slices.Equal(initial.Paused, []string{"2026-12-03"}) ||
		initial.Trigger != "After lunch" || initial.Created != "2026-12-01" {
		t.Fatalf("habit fields or history were lost: %+v", initial)
	}
	for _, goal := range []string{"habit-goal", "legacy-goal"} {
		response := request("GET", "/api/goals/"+goal, "", owner, "", 200)
		if !strings.Contains(response.Body.String(), `"sample-0"`) {
			t.Fatalf("import lost the link to %s: %s", goal, response.Body)
		}
	}
	request("GET", habit, "", other, "", 404)
	request("PATCH", habit+"/days/2026-12-03", `{"done":true}`, other, `"1"`, 404)
	request("PATCH", habit+"/days/2026-12-03", `{"done":true}`, owner, `"1"`, 422)
	request("PATCH", habit+"/days/2026-12-02", `{"paused":true}`, owner, `"1"`, 422)
	request("PATCH", habit+"/days/2026-12-04", `{"paused":true}`, owner, `"1"`, 422)
	request("PATCH", habit+"/days/2026-12-03", `{"paused":false}`, owner, `"1"`, 200)
	request("PATCH", habit+"/days/2026-12-03", `{"done":true}`, owner, `"1"`, 412)
	request("PATCH", habit+"/days/2026-12-03", `{"done":true}`, owner, `"2"`, 200)
	request("PUT", habit, `{"name":"Edited on server","days":[4]}`, owner, `"3"`, 200)
	request("PATCH", habit+"/days/2026-12-02", `{"done":false}`, owner, `"4"`, 200)
	importHabits(importCount{Skipped: 1})
	edited := getHabit()
	if edited.Name != "Edited on server" || !slices.Equal(edited.Days, []int16{4}) ||
		!slices.Equal(edited.Done, []string{"2026-12-03"}) || len(edited.Paused) != 0 {
		t.Fatalf("reimport overwrote edits or restored removed dates: %+v", edited)
	}
	request("DELETE", habit, "", owner, `"5"`, 204)
	importHabits(importCount{Skipped: 1})
	request("GET", habit, "", owner, "", 404)
	for _, goal := range []string{"habit-goal", "legacy-goal"} {
		response := request("GET", "/api/goals/"+goal, "", owner, "", 200)
		if strings.Contains(response.Body.String(), `"sample-0"`) {
			t.Fatalf("deleted habit is still linked to %s: %s", goal, response.Body)
		}
	}
}
