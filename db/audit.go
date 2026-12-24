package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AuditLog is one platform audit record (login, user/role management, config changes).
type AuditLog struct {
	ID        int64           `json:"id"`
	CreatedAt time.Time       `json:"created_at"`
	Actor     string          `json:"actor"`
	Category  string          `json:"category"`
	Action    string          `json:"action"`
	Result    string          `json:"result"`
	IP        string          `json:"ip"`
	Message   string          `json:"message"`
	Detail    json.RawMessage `json:"detail"`
}

// RecordAudit appends one audit log row (best-effort).
func (d *DB) RecordAudit(ctx context.Context, actor, category, action, result, ip, message string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, _ := json.Marshal(detail)
	_, err := d.ExecContext(ctx, `INSERT INTO audit_logs(actor, category, action, result, ip, message, detail)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb)`,
		actor, category, action, result, ip, message, string(raw))
	return err
}

// AuditFilter narrows the audit log list.
type AuditFilter struct {
	Actor    string
	Category string
	Action   string
	Result   string
	Query    string
}

// ListAuditLogs returns newest-first audit records plus total count.
func (d *DB) ListAuditLogs(f AuditFilter, page, size int) ([]*AuditLog, int, error) {
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	var conds []string
	var args []any
	addEq := func(col, val string) {
		if val = strings.TrimSpace(val); val != "" {
			args = append(args, val)
			conds = append(conds, col+"=$"+itoa64(int64(len(args))))
		}
	}
	addEq("actor", f.Actor)
	addEq("category", f.Category)
	addEq("action", f.Action)
	addEq("result", f.Result)
	if q := strings.TrimSpace(f.Query); q != "" {
		escaped := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(q)
		args = append(args, "%"+escaped+"%")
		n := itoa64(int64(len(args)))
		conds = append(conds, fmt.Sprintf("(message ILIKE $%s ESCAPE '\\' OR actor ILIKE $%s ESCAPE '\\')", n, n))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := d.QueryRowContext(context.Background(), "SELECT count(*) FROM audit_logs"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	pageArgs := append(append([]any{}, args...), size, (page-1)*size)
	limitArg := itoa64(int64(len(args) + 1))
	offsetArg := itoa64(int64(len(args) + 2))
	rows, err := d.Query("SELECT id, created_at, actor, category, action, result, ip, message, detail::text FROM audit_logs"+
		where+" ORDER BY id DESC LIMIT $"+limitArg+" OFFSET $"+offsetArg, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*AuditLog{}
	for rows.Next() {
		var a AuditLog
		var detail string
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.Actor, &a.Category, &a.Action, &a.Result, &a.IP, &a.Message, &detail); err != nil {
			return nil, 0, err
		}
		if strings.TrimSpace(detail) != "" {
			a.Detail = json.RawMessage(detail)
		} else {
			a.Detail = json.RawMessage("{}")
		}
		out = append(out, &a)
	}
	return out, total, rows.Err()
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
