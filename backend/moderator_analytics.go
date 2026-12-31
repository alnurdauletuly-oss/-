package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"slices"
	"time"
)

const analyticsDayMS = int64(24 * time.Hour / time.Millisecond)
const analyticsEpoch = int64(-5 * time.Hour / time.Millisecond)
const analyticsReportDays = 90
const analyticsReportEventLimit = 100000

type analyticsReport struct {
	Epoch       int64               `json:"epoch"`
	EarliestDay int64               `json:"earliestDay"`
	LatestDay   int64               `json:"latestDay"`
	People      []*analyticsPerson  `json:"people"`
	Sessions    []*analyticsSession `json:"sessions"`
}

type analyticsPerson struct {
	ID        string `json:"id"`
	Nickname  string `json:"nickname"`
	Source    string `json:"source"`
	Device    string `json:"device"`
	Day       int64  `json:"day"`
	Landing   bool   `json:"landing"`
	Opened    bool   `json:"opened"`
	Activated bool   `json:"activated"`
	D1        bool   `json:"d1"`
	D7        bool   `json:"d7"`

	lastAction int64
	appDays    map[int64]bool
}

type analyticsSession struct {
	ID             string              `json:"id"`
	PersonID       string              `json:"personId"`
	Day            int64               `json:"day"`
	Start          int64               `json:"start"`
	First          bool                `json:"first"`
	LandingFirst   bool                `json:"landingFirst"`
	ActiveSeconds  int                 `json:"activeSeconds"`
	ActiveSections map[string]int      `json:"activeSections"`
	Events         []analyticsTimeline `json:"events"`
}

type analyticsTimeline struct {
	At      int64  `json:"at"`
	Section string `json:"section"`
	Label   string `json:"label"`
	Primary bool   `json:"primary,omitempty"`
	Error   string `json:"error,omitempty"`
}

var analyticsSections = map[string]string{
	"landing": "Лендинг", "home": "Сегодня", "tasks": "Задачи", "calendar": "Календарь", "habits": "Привычки",
	"goals": "Цели", "focus": "Фокус", "notes": "Заметки", "journal": "Дневник", "mind": "Карта мыслей",
	"analytics": "Аналитика", "sections": "Все разделы", "support": "Поддержка", "avoidance": "Счётчик отказа", "other": "Другой раздел",
}

var analyticsActions = map[string]string{
	"task_created": "Создал задачу", "habit_done": "Отметил привычку", "goal_created": "Создал цель",
	"focus_finished": "Завершил сессию фокуса",
}

func (app *application) storeAnalytics(w http.ResponseWriter, r *http.Request) {
	batch, ok := readAnalyticsBatch(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var account string
	if digest := app.sessionDigest(r); digest != nil && slices.ContainsFunc(batch.Events, func(event analyticsEvent) bool { return event.SignedIn }) {
		err := app.db.QueryRow(ctx, `SELECT user_id::text FROM sessions WHERE token_hash=$1 AND expires_at>now()`, digest).Scan(&account)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			databaseError(w, "resolve analytics session", err)
			return
		}
	}
	_, err := app.db.Exec(ctx, `WITH received AS (
		SELECT e.*,count(*) OVER(PARTITION BY id)-1 AS retries
		FROM jsonb_to_recordset($1::jsonb) AS e(id uuid, visitor uuid, visit uuid, site text, section text,
			kind text, seconds integer, bridge text, device text, source text, occurred bigint,"signedIn" boolean,"utmSource" text,"utmCampaign" text,"utmContent" text)
	)
	INSERT INTO analytics_events (id,visitor,visit,site,section,kind,seconds,bridge,device,source,occurred,pilot_account,pilot_retries,utm_source,utm_campaign,utm_content)
		SELECT DISTINCT ON(id) id,visitor,visit,site,section,kind,seconds,NULLIF(bridge,'')::uuid,device,source,occurred,
			CASE WHEN "signedIn" THEN NULLIF($2,'')::uuid ELSE NULL END,retries,
			COALESCE("utmSource",''),COALESCE("utmCampaign",''),COALESCE("utmContent",'')
		FROM received ORDER BY id,occurred
		ON CONFLICT (id) DO UPDATE SET pilot_retries=least(2147483647,analytics_events.pilot_retries::bigint+1+EXCLUDED.pilot_retries)`,
		batch.Events, account)
	if err != nil {
		databaseError(w, "store analytics events", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (app *application) authorizeModerator(w http.ResponseWriter, r *http.Request) bool {
	if app.secureCookies {
		return app.authorizeModeratorFeed(w, r)
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(w, http.StatusForbidden, "cross_origin_request")
		return false
	}
	return true
}

func (app *application) authorizeModeratorFeed(w http.ResponseWriter, r *http.Request) bool {
	if app.moderatorToken == "" || subtle.ConstantTimeCompare(
		[]byte(r.Header.Get("Authorization")), []byte("Bearer "+app.moderatorToken)) != 1 {
		fail(w, http.StatusUnauthorized, "moderator_authentication_required")
		return false
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(w, http.StatusForbidden, "cross_origin_request")
		return false
	}
	return true
}

func (app *application) getModeratorAnalytics(w http.ResponseWriter, r *http.Request) {
	if !app.authorizeModerator(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	latest := analyticsDay(time.Now().UnixMilli())
	earliest := latest - analyticsReportDays + 1
	rows, err := app.db.Query(ctx, `SELECT id::text,visitor::text,visit::text,site,section,kind,seconds,
		COALESCE(bridge::text,''),device,source,occurred FROM analytics_events
		WHERE occurred >= $1 AND occurred < $2 ORDER BY occurred,id LIMIT $3`,
		analyticsMidnight(earliest), analyticsMidnight(latest+1), analyticsReportEventLimit+1)
	if err != nil {
		databaseError(w, "read analytics report", err)
		return
	}
	defer rows.Close()
	var events []analyticsEvent
	for rows.Next() {
		var event analyticsEvent
		if err := rows.Scan(&event.ID, &event.Visitor, &event.Visit, &event.Site, &event.Section, &event.Kind,
			&event.Seconds, &event.Bridge, &event.Device, &event.Source, &event.Occurred); err != nil {
			databaseError(w, "read analytics event", err)
			return
		}
		if len(events) == analyticsReportEventLimit {
			fail(w, http.StatusServiceUnavailable, "analytics_report_limit")
			return
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		databaseError(w, "read analytics report", err)
		return
	}
	respond(w, http.StatusOK, buildAnalyticsReport(events, earliest, latest))
}

func analyticsDay(ms int64) int64       { return (ms - analyticsEpoch) / analyticsDayMS }
func analyticsMidnight(day int64) int64 { return analyticsEpoch + day*analyticsDayMS }

func buildAnalyticsReport(events []analyticsEvent, earliest, latest int64) analyticsReport {
	report := analyticsReport{Epoch: analyticsEpoch, EarliestDay: earliest, LatestDay: latest,
		People: []*analyticsPerson{}, Sessions: []*analyticsSession{}}
	people := make(map[string]*analyticsPerson)
	sessions := make(map[string]*analyticsSession)
	type bridgeKey struct{ visitor, id string }
	launches := make(map[bridgeKey]int64)
	joins := make(map[string]int64)
	for _, event := range events {
		if event.Kind == "launch" {
			key := bridgeKey{visitor: event.Visitor, id: event.Bridge}
			if _, exists := launches[key]; !exists {
				launches[key] = event.Occurred
			}
		}
	}

	for _, event := range events {
		day := analyticsDay(event.Occurred)
		person, exists := people[event.Visitor]
		if !exists {
			person = &analyticsPerson{ID: event.Visitor, Nickname: "Участник " + event.Visitor[:8],
				Source: event.Source, Device: event.Device, Day: day, appDays: make(map[int64]bool)}
			people[event.Visitor] = person
			report.People = append(report.People, person)
		}
		firstLanding := event.Site == "landing" && !person.Landing
		if firstLanding {
			person.Landing = true
			person.Source = event.Source
			person.Device = event.Device
			person.Day = day
		}
		if event.Site == "app" {
			person.appDays[day] = true
		}
		key := bridgeKey{visitor: event.Visitor, id: event.Bridge}
		switch event.Kind {
		case "join":
			if launched, ok := launches[key]; ok && event.Occurred >= launched && event.Occurred-launched <= int64(30*time.Minute/time.Millisecond) {
				if _, joined := joins[event.Visitor]; !joined {
					joins[event.Visitor] = event.Occurred
				}
			}
		}

		id := fmt.Sprintf("%s.%s.%d", event.Visitor, event.Visit, day)
		session := sessions[id]
		if session == nil {
			session = &analyticsSession{ID: id, PersonID: person.ID, Day: day, First: !exists,
				Start: (event.Occurred - analyticsMidnight(day)) / 1000, Events: []analyticsTimeline{},
				ActiveSections: make(map[string]int)}
			sessions[id] = session
			report.Sessions = append(report.Sessions, session)
		}
		session.LandingFirst = session.LandingFirst || firstLanding
		section := analyticsSections[event.Section]
		if event.Kind == "active" {
			if event.Site == "app" {
				session.ActiveSeconds += event.Seconds
				session.ActiveSections[section] += event.Seconds
			}
			continue
		}
		row := analyticsTimeline{At: (event.Occurred-analyticsMidnight(day))/1000 - session.Start, Section: section}
		if action, primary := analyticsActions[event.Kind]; primary {
			row.Primary = true
			row.Label = action
			person.lastAction = event.Occurred
		} else {
			switch event.Kind {
			case "arrive":
				if event.Site == "landing" {
					row.Label = "Открыл лендинг"
				} else {
					row.Label = "Открыл JOSPAT"
				}
			case "launch":
				row.Label = "Нажал «Открыть JOSPAT»"
			case "join":
				row.Label = "Перешёл с лендинга"
			case "view":
				row.Label = "Открыл раздел"
			case "runtime_error":
				row.Label, row.Error = "Ошибка интерфейса", "runtime_error"
			case "save_error":
				row.Label, row.Error = "Ошибка сохранения", "save_error"
			}
		}
		session.Events = append(session.Events, row)
	}
	for _, person := range report.People {
		if person.Landing {
			join, ok := joins[person.ID]
			person.Opened = ok
			person.Activated = ok && person.lastAction >= join
		} else {
			person.Opened = len(person.appDays) > 0
			person.Activated = person.lastAction != 0
		}
		person.D1 = person.appDays[person.Day+1]
		person.D7 = person.appDays[person.Day+7]
	}
	return report
}
