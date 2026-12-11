package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type trafficRepository struct{ db *sql.DB }

func NewTrafficRepository(db *sql.DB) service.TrafficRepository { return &trafficRepository{db: db} }
func (r *trafficRepository) Initialize(ctx context.Context, zone string) (traffic.Metadata, error) {
	_, err := r.db.ExecContext(ctx, `INSERT INTO traffic_metadata(id,timezone) VALUES(1,$1) ON CONFLICT(id) DO NOTHING`, zone)
	if err != nil {
		return traffic.Metadata{}, err
	}
	return r.Metadata(ctx)
}
func (r *trafficRepository) Metadata(ctx context.Context) (traffic.Metadata, error) {
	var m traffic.Metadata
	err := r.db.QueryRowContext(ctx, `SELECT started_at, timezone,
 (SELECT MAX(updated_at) FROM traffic_instances),
 EXISTS(SELECT 1 FROM traffic_instances WHERE NOT stopped AND updated_at < NOW()-$1::bigint*INTERVAL '1 second')
 FROM traffic_metadata WHERE id=1`, int64(traffic.HeartbeatTimeout/time.Second)).Scan(&m.StartedAt, &m.Timezone, &m.UpdatedAt, &m.Stale)
	if err != nil {
		return m, err
	}
	loc, err := time.LoadLocation(m.Timezone)
	if err != nil {
		return m, err
	}
	m.Today = time.Now().In(loc).Format(time.DateOnly)
	if m.CollectionDelayed(time.Now()) {
		m.Stale = true
	}
	return m, nil
}
func (r *trafficRepository) Save(ctx context.Context, instance string, rows []traffic.Bucket, stopped bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Absolute monotonic snapshots, never +=: network failures after COMMIT are safe to retry.
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO traffic_daily(bucket_date,instance_id,account_id,client_received_bytes,client_sent_bytes,upstream_received_bytes,upstream_sent_bytes)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(bucket_date,instance_id,account_id) DO UPDATE SET
 client_received_bytes=GREATEST(traffic_daily.client_received_bytes,EXCLUDED.client_received_bytes),
 client_sent_bytes=GREATEST(traffic_daily.client_sent_bytes,EXCLUDED.client_sent_bytes),
 upstream_received_bytes=GREATEST(traffic_daily.upstream_received_bytes,EXCLUDED.upstream_received_bytes),
 upstream_sent_bytes=GREATEST(traffic_daily.upstream_sent_bytes,EXCLUDED.upstream_sent_bytes)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, b := range rows {
		if _, err = stmt.ExecContext(ctx, b.Date, instance, b.AccountID, b.ClientReceived, b.ClientSent, b.UpstreamReceived, b.UpstreamSent); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO traffic_instances(instance_id,updated_at,stopped) VALUES($1,NOW(),$2)
 ON CONFLICT(instance_id) DO UPDATE SET updated_at=EXCLUDED.updated_at,stopped=EXCLUDED.stopped`, instance, stopped)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const trafficSums = `COALESCE(SUM(client_received_bytes),0),COALESCE(SUM(client_sent_bytes),0),COALESCE(SUM(upstream_received_bytes),0),COALESCE(SUM(upstream_sent_bytes),0)`

// Totals scans daily rollups once for the dashboard's all-time counters and
// the existing today/month fields. It never reads individual usage logs.
func (r *trafficRepository) Totals(ctx context.Context, today string) (service.TrafficTotals, error) {
	var totals service.TrafficTotals
	err := r.db.QueryRowContext(ctx, `SELECT `+trafficSums+`,
 COALESCE(SUM(client_received_bytes) FILTER (WHERE bucket_date=$1::date),0),
 COALESCE(SUM(client_sent_bytes) FILTER (WHERE bucket_date=$1::date),0),
 COALESCE(SUM(upstream_received_bytes) FILTER (WHERE bucket_date=$1::date),0),
 COALESCE(SUM(upstream_sent_bytes) FILTER (WHERE bucket_date=$1::date),0),
 COALESCE(SUM(client_received_bytes) FILTER (WHERE bucket_date>=$2::date),0),
 COALESCE(SUM(client_sent_bytes) FILTER (WHERE bucket_date>=$2::date),0),
 COALESCE(SUM(upstream_received_bytes) FILTER (WHERE bucket_date>=$2::date),0),
 COALESCE(SUM(upstream_sent_bytes) FILTER (WHERE bucket_date>=$2::date),0)
 FROM traffic_daily WHERE bucket_date<=$1::date`, today, today[:7]+"-01").Scan(
		&totals.TotalBytes.ClientReceived, &totals.TotalBytes.ClientSent, &totals.TotalBytes.UpstreamReceived, &totals.TotalBytes.UpstreamSent,
		&totals.TodayBytes.ClientReceived, &totals.TodayBytes.ClientSent, &totals.TodayBytes.UpstreamReceived, &totals.TodayBytes.UpstreamSent,
		&totals.MonthBytes.ClientReceived, &totals.MonthBytes.ClientSent, &totals.MonthBytes.UpstreamReceived, &totals.MonthBytes.UpstreamSent,
	)
	return totals, err
}

func (r *trafficRepository) Sum(ctx context.Context, start, end string) (traffic.Bytes, error) {
	var b traffic.Bytes
	err := r.db.QueryRowContext(ctx, `SELECT `+trafficSums+` FROM traffic_daily WHERE bucket_date BETWEEN $1::date AND $2::date`, start, end).Scan(&b.ClientReceived, &b.ClientSent, &b.UpstreamReceived, &b.UpstreamSent)
	return b, err
}
func (r *trafficRepository) Daily(ctx context.Context, start, end string) (map[string]traffic.Bytes, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT to_char(bucket_date,'YYYY-MM-DD'),`+trafficSums+` FROM traffic_daily WHERE bucket_date BETWEEN $1::date AND $2::date GROUP BY bucket_date ORDER BY bucket_date`, start, end)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]traffic.Bytes)
	for rows.Next() {
		var date string
		var b traffic.Bytes
		if err := rows.Scan(&date, &b.ClientReceived, &b.ClientSent, &b.UpstreamReceived, &b.UpstreamSent); err != nil {
			return nil, err
		}
		out[date] = b
	}
	return out, rows.Err()
}
func (r *trafficRepository) Accounts(ctx context.Context, start, end, search string, page, size int) ([]service.TrafficAccount, int, error) {
	// LEFT JOIN without deleted_at filtering preserves soft/hard deleted account history.
	const from = ` FROM traffic_daily t LEFT JOIN accounts a ON a.id=t.account_id
 WHERE t.bucket_date BETWEEN $1::date AND $2::date AND t.account_id>0
 AND ($3='' OR strpos(lower(COALESCE(a.name,'')),lower($3))>0 OR t.account_id::text=$3)`
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT t.account_id)`+from, start, end, search).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT t.account_id,COALESCE(a.name,'#'||t.account_id::text),a.id IS NULL OR a.deleted_at IS NOT NULL,
 SUM(t.upstream_received_bytes),SUM(t.upstream_sent_bytes)`+from+`
 GROUP BY t.account_id,a.id,a.name,a.deleted_at
 ORDER BY SUM(t.upstream_received_bytes)+SUM(t.upstream_sent_bytes) DESC,t.account_id ASC LIMIT $4 OFFSET $5`, start, end, search, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.TrafficAccount, 0)
	for rows.Next() {
		var a service.TrafficAccount
		if err := rows.Scan(&a.AccountID, &a.AccountName, &a.Deleted, &a.UpstreamReceived, &a.UpstreamSent); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

func (r *trafficRepository) BatchAccounts(ctx context.Context, ids []int64, today string) (map[int64]service.TrafficAccountWindow, error) {
	out := make(map[int64]service.TrafficAccountWindow, len(ids))
	for _, id := range ids {
		out[id] = service.TrafficAccountWindow{}
	}
	if len(ids) == 0 {
		return out, nil
	}
	// Scope historical failures to instances with persisted traffic for this
	// account in the displayed month. Joining the instance primary key keeps
	// byte totals unchanged and does not add queries or scan usage_logs.
	rows, err := r.db.QueryContext(ctx, `SELECT t.account_id,
 COALESCE(SUM(t.upstream_received_bytes) FILTER (WHERE t.bucket_date=$2::date),0),
 COALESCE(SUM(t.upstream_sent_bytes) FILTER (WHERE t.bucket_date=$2::date),0),
 COALESCE(SUM(t.upstream_received_bytes),0),COALESCE(SUM(t.upstream_sent_bytes),0),
 BOOL_OR(i.instance_id IS NULL OR (NOT i.stopped AND i.updated_at < NOW()-$4::bigint*INTERVAL '1 second'))
 FROM traffic_daily t LEFT JOIN traffic_instances i ON i.instance_id=t.instance_id
 WHERE t.account_id=ANY($1) AND t.bucket_date BETWEEN $3::date AND $2::date
 GROUP BY t.account_id`, pq.Array(ids), today, today[:7]+"-01", int64(traffic.HeartbeatTimeout/time.Second))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var value service.TrafficAccountWindow
		if err := rows.Scan(&id, &value.TodayBytes.UpstreamReceived, &value.TodayBytes.UpstreamSent, &value.MonthBytes.UpstreamReceived, &value.MonthBytes.UpstreamSent, &value.Stale); err != nil {
			return nil, err
		}
		out[id] = value
	}
	return out, rows.Err()
}
