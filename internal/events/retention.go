package events

import (
	"context"
	"log/slog"
	"time"

	"github.com/Aftab700/knock/internal/db"
)

// RunRetention performs one bounded batch per zone on each pass. It revisits
// full batches sooner so backlogs can drain while other zones still get a turn.
func RunRetention(ctx context.Context, store *db.Store, logger *slog.Logger) {
	for ctx.Err() == nil {
		delay := time.Minute
		var after int64
		for ctx.Err() == nil {
			queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			zones, err := store.RetentionZonesAfter(queryCtx, after)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("list zones for interaction retention", "error", err)
				}
				break
			}
			if len(zones) == 0 {
				break
			}
			for _, zoneID := range zones {
				if ctx.Err() != nil {
					return
				}
				batchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				deleted, err := store.PruneInteractions(batchCtx, zoneID)
				cancel()
				if err != nil && ctx.Err() == nil {
					logger.Warn("apply interaction retention", "zone_id", zoneID, "error", err)
				}
				if deleted == db.RetentionBatchSize {
					delay = time.Second
				}
			}
			after = zones[len(zones)-1]
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
