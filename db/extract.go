package db

import "strings"

// ExplorationSynthesis returns the agent-generated output text for an exploration
// (mainagent synthesis first, then planner/worker) for retroactive finding extraction.
func (d *DB) ExplorationSynthesis(expID int64, maxChars int) string {
	rows, err := d.Query(`
		SELECT worker, COALESCE(NULLIF(detail,''), summary, '') AS content
		FROM activity
		WHERE exploration_id=$1 AND kind IN ('text','result') AND COALESCE(NULLIF(detail,''), summary, '') <> ''
		ORDER BY (worker='mainagent') DESC, id ASC`, expID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var worker, content string
		if err := rows.Scan(&worker, &content); err != nil {
			break
		}
		if b.Len()+len(content) > maxChars {
			remain := maxChars - b.Len()
			if remain > 200 {
				b.WriteString("\n【" + worker + "】\n")
				b.WriteString(content[:remain])
			}
			break
		}
		b.WriteString("\n【" + worker + "】\n")
		b.WriteString(content)
	}
	return b.String()
}

// ExplorationBeginNode returns the origin/begin node id of an exploration root.
func (d *DB) ExplorationBeginNode(expID int64) int64 {
	var id int64
	if err := d.QueryRow(`SELECT id FROM exploration_nodes WHERE exploration_id=$1 AND kind='fact' AND state='origin' ORDER BY id LIMIT 1`, expID).Scan(&id); err == nil && id > 0 {
		return id
	}
	_ = d.QueryRow(`SELECT id FROM exploration_nodes WHERE exploration_id=$1 AND kind='goal' ORDER BY id LIMIT 1`, expID).Scan(&id)
	return id
}
