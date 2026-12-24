package db

import (
	"strconv"
	"strings"
)

// 漏洞↔流量关联数据层（PG 存关联，报文正文在 traffic 包的 SQLite 索引 + 文件树）。
// 服务端 key 为独立 findings.id（finding_id）。

// LinkFindingTraffic links exchange ids to a finding (idempotent).
func (d *DB) LinkFindingTraffic(findingID int64, exchangeIDs []string, source string) error {
	if findingID <= 0 || len(exchangeIDs) == 0 {
		return nil
	}
	if source == "" {
		source = "auto"
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, ex := range exchangeIDs {
		ex = strings.TrimSpace(ex)
		if ex == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO finding_traffic(finding_id, exchange_id, source)
			VALUES ($1,$2,$3) ON CONFLICT (finding_id, exchange_id) DO NOTHING`, findingID, ex, source); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) UnlinkFindingTraffic(findingID int64, exchangeID string) error {
	_, err := d.Exec(`DELETE FROM finding_traffic WHERE finding_id=$1 AND exchange_id=$2`, findingID, strings.TrimSpace(exchangeID))
	return err
}

func (d *DB) ListFindingTrafficIDs(findingID int64) ([]string, error) {
	rows, err := d.Query(`SELECT exchange_id FROM finding_traffic WHERE finding_id=$1 ORDER BY created_at, exchange_id`, findingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (d *DB) CountFindingTraffic(findingIDs []int64) map[int64]int {
	out := map[int64]int{}
	if len(findingIDs) == 0 {
		return out
	}
	parts := make([]string, len(findingIDs))
	args := make([]any, len(findingIDs))
	for i, id := range findingIDs {
		parts[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	rows, err := d.Query(`SELECT finding_id, count(*) FROM finding_traffic WHERE finding_id IN (`+strings.Join(parts, ",")+`) GROUP BY finding_id`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		var c int
		if rows.Scan(&n, &c) == nil {
			out[n] = c
		}
	}
	return out
}
