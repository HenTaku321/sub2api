package admin

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// listAccountsWithSort shares ordering with the compact billing-refresh
// endpoint. Capacity means the active count, not the configured slot limit or
// utilization percentage. Only IDs and Redis counts are read for the full
// filtered set; account details are hydrated for the requested page alone.
func (h *AccountHandler) listAccountsWithSort(ctx context.Context, page, pageSize int, platform, accountType, status, search string, groupID int64, privacyMode, sortBy, sortOrder string) ([]service.Account, int64, map[int64]int, error) {
	if !strings.EqualFold(strings.TrimSpace(sortBy), "capacity") {
		accounts, total, err := h.adminService.ListAccounts(ctx, page, pageSize, platform, accountType, status, search, groupID, privacyMode, sortBy, sortOrder)
		return accounts, total, nil, err
	}
	reader, ok := h.adminService.(service.AccountListIDsProvider)
	if !ok {
		return nil, 0, nil, fmt.Errorf("account capacity sorting unavailable")
	}
	ids, err := reader.ListAccountIDsWithFilters(ctx, platform, accountType, status, search, groupID, privacyMode)
	if err != nil {
		return nil, 0, nil, err
	}
	total := int64(len(ids))
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortOrder: sortOrder}
	start := params.Offset()
	if start >= len(ids) {
		return []service.Account{}, total, map[int64]int{}, nil
	}
	if h.concurrencyService == nil {
		return nil, 0, nil, fmt.Errorf("account concurrency service unavailable")
	}
	counts, err := h.concurrencyService.GetAccountConcurrencyBatch(ctx, ids)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("read account concurrency for sorting: %w", err)
	}
	desc := params.NormalizedSortOrder(pagination.SortOrderAsc) == pagination.SortOrderDesc
	sort.Slice(ids, func(i, j int) bool {
		left, right := counts[ids[i]], counts[ids[j]]
		if left == right {
			if desc {
				return ids[i] > ids[j]
			}
			return ids[i] < ids[j]
		}
		if desc {
			return left > right
		}
		return left < right
	})
	end := min(start+params.Limit(), len(ids))
	pageIDs := ids[start:end]
	accounts, err := h.adminService.GetAccountsByIDs(ctx, pageIDs)
	if err != nil {
		return nil, 0, nil, err
	}
	byID := make(map[int64]*service.Account, len(accounts))
	for _, account := range accounts {
		if account != nil {
			byID[account.ID] = account
		}
	}
	result := make([]service.Account, 0, len(pageIDs))
	pageCounts := make(map[int64]int, len(pageIDs))
	for _, id := range pageIDs {
		if account := byID[id]; account != nil {
			result = append(result, *account)
			pageCounts[id] = counts[id]
		}
	}
	// Display the same snapshot used for sorting; a second Redis read could
	// already produce counts that appear to contradict the returned order.
	return result, total, pageCounts, nil
}
