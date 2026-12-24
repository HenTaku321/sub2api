package admin

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type accountListCounts struct {
	concurrency map[int64]int
	rpm         map[int64]int
}

// listAccountsWithSort shares ordering with the compact billing-refresh
// endpoint. Capacity means the active count, not the configured slot limit or
// utilization percentage. Break ties by current RPM, then ID. Only IDs and
// Redis counters are read for the full filtered set; only hydrate the page.
func (h *AccountHandler) listAccountsWithSort(ctx context.Context, page, pageSize int, platform, accountType, status, search string, groupID int64, privacyMode, sortBy, sortOrder string) ([]service.Account, int64, accountListCounts, error) {
	var pageCounts accountListCounts
	if !strings.EqualFold(strings.TrimSpace(sortBy), "capacity") {
		accounts, total, err := h.adminService.ListAccounts(ctx, page, pageSize, platform, accountType, status, search, groupID, privacyMode, sortBy, sortOrder)
		return accounts, total, pageCounts, err
	}
	reader, ok := h.adminService.(service.AccountListIDsProvider)
	if !ok {
		return nil, 0, pageCounts, fmt.Errorf("account capacity sorting unavailable")
	}
	ids, err := reader.ListAccountIDsWithFilters(ctx, platform, accountType, status, search, groupID, privacyMode)
	if err != nil {
		return nil, 0, pageCounts, err
	}
	total := int64(len(ids))
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortOrder: sortOrder}
	start := params.Offset()
	if start >= len(ids) {
		pageCounts.concurrency = map[int64]int{}
		return []service.Account{}, total, pageCounts, nil
	}
	if h.concurrencyService == nil {
		return nil, 0, pageCounts, fmt.Errorf("account concurrency service unavailable")
	}
	counts, err := h.concurrencyService.GetAccountConcurrencyBatch(ctx, ids)
	if err != nil {
		return nil, 0, pageCounts, fmt.Errorf("read account concurrency for sorting: %w", err)
	}
	var rpmCounts map[int64]int
	if h.rpmCache != nil {
		rpmCounts, err = h.rpmCache.GetRPMBatch(ctx, ids)
		if err != nil {
			return nil, 0, pageCounts, fmt.Errorf("read account RPM for sorting: %w", err)
		}
	}
	desc := params.NormalizedSortOrder(pagination.SortOrderAsc) == pagination.SortOrderDesc
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if desc {
			a, b = b, a
		}
		if counts[a] != counts[b] {
			return counts[a] < counts[b]
		}
		if rpmCounts[a] != rpmCounts[b] {
			return rpmCounts[a] < rpmCounts[b]
		}
		return a < b
	})
	end := min(start+params.Limit(), len(ids))
	pageIDs := ids[start:end]
	accounts, err := h.adminService.GetAccountsByIDs(ctx, pageIDs)
	if err != nil {
		return nil, 0, pageCounts, err
	}
	byID := make(map[int64]*service.Account, len(accounts))
	for _, account := range accounts {
		if account != nil {
			byID[account.ID] = account
		}
	}
	result := make([]service.Account, 0, len(pageIDs))
	pageCounts.concurrency = make(map[int64]int, len(pageIDs))
	pageCounts.rpm = make(map[int64]int, len(pageIDs))
	for _, id := range pageIDs {
		if account := byID[id]; account != nil {
			result = append(result, *account)
			pageCounts.concurrency[id] = counts[id]
			if rpmCounts != nil && account.GetBaseRPM() > 0 {
				pageCounts.rpm[id] = rpmCounts[id]
			}
		}
	}
	// Display the same snapshot used for sorting; a second Redis read could
	// already produce counts that appear to contradict the returned order.
	return result, total, pageCounts, nil
}
