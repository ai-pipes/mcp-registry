package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// auditEntry is one record of AuditList (packages/contracts/src/audit.ts). IP, RequestID and Via
// are the request context the record was written in (null where there was none, and for every
// record written before 2.3).
type auditEntry struct {
	ID        string          `json:"id"`
	At        string          `json:"at"`
	ActorID   *string         `json:"actorId"`
	Action    string          `json:"action"`
	Target    *string         `json:"target"`
	Meta      json.RawMessage `json:"meta"`
	IP        *string         `json:"ip"`
	RequestID *string         `json:"requestId"`
	Via       *string         `json:"via"`
}

// The longest action filter and the most codes of one request (AuditQuery.action, actions).
const (
	auditActionMax  = 100
	auditActionsMax = 60
)

// auditFilter is a parsed AuditQuery: every field nil is the whole log.
type auditFilter struct {
	before, actor, action *string
	// actions are the wanted actions, distinct; none means no such filter. Never with action.
	actions  []string
	from, to *time.Time
}

// sql is the query of the filter, newest first by the numeric id: only the conditions given are in
// the text, so each one meets its index (audit_log_actor_idx, audit_log_action_idx,
// audit_log_at_idx) instead of an "$n is null or ..." the planner cannot use.
func (f auditFilter) sql(limit int) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.before != nil {
		add("audit_log.id < ?::text::bigint", *f.before)
	}
	if f.actor != nil {
		add("actor_id = ?::text::uuid", *f.actor)
	}
	if f.action != nil {
		add("action = ?", *f.action)
	}
	if f.from != nil {
		add("at >= ?", *f.from)
	}
	if f.to != nil {
		add("at <= ?", *f.to)
	}
	args = append(args, limit)
	limitArg := "$" + strconv.Itoa(len(args))
	from := "platform.audit_log"
	if len(f.actions) > 0 {
		args = append(args, f.actions)
		from = newestOfEach("$"+strconv.Itoa(len(args)), where, limitArg)
		where = nil
	}
	q := `select id::text as id, at, actor_id::text, action, target, meta::text, host(ip), request_id, via
		from ` + from
	if len(where) > 0 {
		q += "\n\t\twhere " + strings.Join(where, " and ")
	}
	// Qualified audit_log.id: the order is the numeric column, not the text alias of the same name
	// (the 1.0.1 fix).
	q += "\n\t\torder by audit_log.id desc\n\t\tlimit " + limitArg
	return q, args
}

// newestOfEach is the source of the filter by several actions: the newest records of each, limit of
// them, that meet the conditions. The equality is written as a range, or the planner may walk the
// primary key from the newest record and pass all the others on its way to a rare action: only
// (action, id) has the order asked for here.
func newestOfEach(actionsArg string, where []string, limitArg string) string {
	conds := append([]string{"action >= wanted.code", "action <= wanted.code"}, where...)
	return `unnest(` + actionsArg + `::text[]) wanted(code)
		cross join lateral (
			select * from platform.audit_log
			where ` + strings.Join(conds, " and ") + `
			order by action desc, audit_log.id desc
			limit ` + limitArg + `
		) audit_log`
}

// parseAuditActions returns the distinct codes of the comma-separated list. Which actions exist is not
// checked: an unknown one finds nothing, as with the filter by one action.
func parseAuditActions(f *httpx.Fields, list string) []string {
	codes := strings.Split(list, ",")
	f.Check(len(codes) <= auditActionsMax, "actions", "must have at most "+strconv.Itoa(auditActionsMax)+" items")
	for _, code := range codes {
		f.Check(code != "", "actions", "must not contain an empty code")
		f.Check(httpx.RuneLen(code) <= auditActionMax, "actions", "each code must be at most "+strconv.Itoa(auditActionMax)+" characters")
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// auditHandler is `GET /api/audit` (v1.0.1:apps/server/src/platform/http/audit-route.ts): what admins did, newest first,
// filtered by actor, action (or several actions) and a time range (from and to inclusive), paged back
// by id with before.
// It reads platform's own table; meta carries no secret values. The session and admin guards are
// the prefix middleware of the platform module, so they run before the query is parsed.
func auditHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var f httpx.Fields
		var filter auditFilter
		if before, ok := f.QueryDigits("before", q, "before", 18); ok {
			filter.before = &before
		}
		limit := f.QueryInt("limit", q, "limit", 1, 500, 100)
		if actor, ok := f.QueryUUID("actor", q, "actor"); ok {
			filter.actor = &actor
		}
		filter.action = f.OptionalQueryString("action", q, "action", 0, auditActionMax)
		if q.Has("actions") {
			filter.actions = parseAuditActions(&f, q.Get("actions"))
			f.Check(filter.action == nil, "actions", "cannot be combined with action")
		}
		if from, ok := f.QueryOffsetDateTime("from", q, "from"); ok {
			filter.from = &from
		}
		if to, ok := f.QueryOffsetDateTime("to", q, "to"); ok {
			filter.to = &to
		}
		f.Check(filter.from == nil || filter.to == nil || !filter.to.Before(*filter.from), "to", "must not be before from")
		if err := f.Err(); err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		query, args := filter.sql(limit)
		rows, err := pool.Query(r.Context(), query, args...)
		if err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		defer rows.Close()
		out := []auditEntry{}
		for rows.Next() {
			var (
				e    auditEntry
				at   time.Time
				meta *string
			)
			if err := rows.Scan(&e.ID, &at, &e.ActorID, &e.Action, &e.Target, &meta, &e.IP, &e.RequestID, &e.Via); err != nil {
				httpx.WriteDomainError(w, r, err)
				return
			}
			e.At = at.UTC().Format("2006-01-02T15:04:05.000Z")
			e.Meta = json.RawMessage("{}")
			if meta != nil && len(*meta) > 0 && (*meta)[0] == '{' {
				e.Meta = json.RawMessage(*meta)
			}
			out = append(out, e)
		}
		if err := rows.Err(); err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
	})
}
