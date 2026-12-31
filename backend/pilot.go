package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type pilotContext struct {
	browser, journey, source, device string
}

func readPilotContext(value string) (pilotContext, bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 4 || !clientUUID.MatchString(parts[0]) || !clientUUID.MatchString(parts[1]) ||
		!analyticsSource(parts[2]) || !slices.Contains([]string{"phone", "tablet", "desktop"}, parts[3]) {
		return pilotContext{}, false
	}
	return pilotContext{parts[0], parts[1], parts[2], parts[3]}, true
}

func analyticsSource(source string) bool {
	return slices.Contains([]string{"direct", "instagram", "telegram", "whatsapp", "tiktok", "referral", "creator", "other"}, source)
}

func (app *application) pilotEnabled(r *http.Request) bool {
	return app.analyticsLocal && r.Header.Get("Sec-GPC") != "1" && r.Header.Get("DNT") != "1"
}

type pilotAction struct {
	kind, correlation string
}

type pilotTask struct {
	ID   string `json:"id"`
	Date string `json:"date"`
	Copy string `json:"copiedFromTaskId"`
	Done bool   `json:"done"`
}

func plannerPilotTasks(planner *taskPlanner) []pilotTask {
	rows := make([]pilotTask, 0, len(planner.tasks))
	for _, item := range planner.tasks {
		rows = append(rows, pilotTask{ID: item.ID, Date: item.Date, Copy: item.CopiedFrom, Done: item.Done})
	}
	return rows
}

func pilotTaskActions(before, after []pilotTask, account string, manual []string) []pilotAction {
	previous := make(map[string]pilotTask, len(before))
	for _, item := range before {
		previous[item.ID] = item
	}
	var actions []pilotAction
	for _, item := range after {
		prior, exists := previous[item.ID]
		if !exists && item.Copy != "" {
			continue
		}
		switch {
		case !exists:
			// Only an opaque correlation key is stored. Task date/name and other content stay in the product.
			key := fmt.Sprintf("%x", sha256.Sum256([]byte(account+"\x00"+item.ID)))
			kind := "pilot_task_create"
			if slices.Contains(manual, item.ID) {
				kind = "pilot_manual_task_create"
			}
			actions = append(actions, pilotAction{kind, key})
			if item.Date != "" {
				actions = append(actions, pilotAction{"pilot_task_schedule", key})
			}
		default:
			if prior.Date != item.Date {
				actions = append(actions, pilotAction{"pilot_task_move", ""})
				if prior.Date == "" && item.Date != "" {
					key := fmt.Sprintf("%x", sha256.Sum256([]byte(account+"\x00"+item.ID)))
					actions = append(actions, pilotAction{"pilot_task_schedule", key})
				}
			}
			if !prior.Done && item.Done {
				actions = append(actions, pilotAction{"pilot_task_complete", ""})
			}
		}
	}
	return actions
}

func readPilotTasks(snapshot json.RawMessage) []pilotTask {
	var fields struct {
		Tasks []pilotTask `json:"tasks"`
	}
	if json.Unmarshal(snapshot, &fields) != nil {
		return nil
	}
	return fields.Tasks
}

// Server producers supply account identity after the underlying operation has succeeded.
// Analytics outages must not turn a committed product mutation into a user-facing error.
func (app *application) recordPilot(r *http.Request, raw, account, section string, actions ...pilotAction) {
	if !app.pilotEnabled(r) || len(actions) == 0 {
		return
	}
	path, ok := readPilotContext(raw)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 800*time.Millisecond)
	defer cancel()
	now := time.Now().UnixMilli()
	type row struct {
		Kind string `json:"kind"`
		Key  string `json:"key"`
	}
	rows := make([]row, 0, len(actions))
	for _, action := range actions {
		rows = append(rows, row{action.kind, action.correlation})
	}
	_, err := app.db.Exec(ctx, `INSERT INTO analytics_events
		(id,visitor,visit,site,section,kind,seconds,device,source,occurred,pilot_account,pilot_key,pilot_sequence)
		SELECT gen_random_uuid(),$1::text::uuid,$2::text::uuid,'app',$3,action->>'kind',0,$4,$5,$6,
			NULLIF($7,'')::uuid,action->>'key',n
		FROM jsonb_array_elements($8::jsonb) WITH ORDINALITY AS items(action,n)`,
		path.browser, path.journey, section, path.device, path.source, now, account, rows)
	if err != nil {
		logGoogleFailure("write pilot events", err)
	}
}

type pilotWire struct {
	analyticsEvent
	Account string `json:"account,omitempty"`
	Key     string `json:"key,omitempty"`
	Retries int    `json:"retries,omitempty"`
}

func (app *application) getPilotEvents(w http.ResponseWriter, r *http.Request) {
	// Never give the raw server-to-server feed the development bypass used by the legacy report.
	if app.moderatorToken == "" {
		fail(w, http.StatusUnauthorized, "moderator_authentication_required")
		return
	}
	if !app.authorizeModeratorFeed(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	now := time.Now().UnixMilli()
	rows, err := app.db.Query(ctx, `SELECT id::text,visitor::text,visit::text,site,section,kind,seconds,
		COALESCE(bridge::text,''),device,source,occurred,pilot_account::text,pilot_key,pilot_retries,utm_source,utm_campaign,utm_content
		FROM analytics_events WHERE occurred >= $1 AND occurred <= $2
		ORDER BY occurred,pilot_sequence,id LIMIT $3`, now-90*analyticsDayMS, now, analyticsReportEventLimit+1)
	if err != nil {
		databaseError(w, "read pilot events", err)
		return
	}
	defer rows.Close()
	events := []pilotWire{}
	for rows.Next() {
		if len(events) == analyticsReportEventLimit {
			fail(w, http.StatusServiceUnavailable, "analytics_report_limit")
			return
		}
		var event pilotWire
		var account sql.NullString
		err = rows.Scan(&event.ID, &event.Visitor, &event.Visit, &event.Site, &event.Section, &event.Kind, &event.Seconds,
			&event.Bridge, &event.Device, &event.Source, &event.Occurred, &account, &event.Key, &event.Retries, &event.UTMSource, &event.UTMCampaign, &event.UTMContent)
		if err != nil {
			databaseError(w, "read pilot event", err)
			return
		}
		event.Account = account.String
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		databaseError(w, "read pilot events", err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"events": events, "now": now})
}
