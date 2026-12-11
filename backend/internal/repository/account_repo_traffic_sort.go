package repository

import (
	entsql "entgo.io/ent/dialect/sql"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// accountTrafficOrder sorts the entire filtered list before pagination. Read
// only the current calendar month's rollups, using the collector's persisted
// timezone, exactly like the account traffic column. No usage-log scan or new
// persisted counter is needed; accounts without traffic have a zero total.
func accountTrafficOrder(sortOrder string) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		const today = "(CURRENT_TIMESTAMP AT TIME ZONE (SELECT timezone FROM traffic_metadata WHERE id=1))::date"
		totals := entsql.Select("account_id").
			AppendSelectExprAs(entsql.Expr("SUM(upstream_received_bytes) + SUM(upstream_sent_bytes)"), "total_bytes").
			From(entsql.Table("traffic_daily")).
			Where(entsql.ExprP("bucket_date BETWEEN date_trunc('month', " + today + ")::date AND " + today)).
			GroupBy("account_id").As("account_traffic")
		s.LeftJoin(totals).On(s.C(dbaccount.FieldID), totals.C("account_id"))
		direction := "ASC"
		tieOrder := entsql.Asc
		if sortOrder == pagination.SortOrderDesc {
			direction = "DESC"
			tieOrder = entsql.Desc
		}
		s.OrderExpr(entsql.Expr("COALESCE(" + totals.C("total_bytes") + ", 0) " + direction))
		s.OrderBy(tieOrder(s.C(dbaccount.FieldID)))
	}
}
