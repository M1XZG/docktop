package engine

import (
	"context"
	"sync"
	"time"
)

type cpuSample struct {
	at                         time.Time
	total, user, kernel        uint64
	system, periods, throttled uint64
}

// collect samples active rows in place. Only a completed poll replaces the
// baseline used for the next round of CPU deltas.
func collect(ctx context.Context, rows []Container, history *map[string]cpuSample, sample func(string, cpuSample) (Metrics, cpuSample, error)) ([]Container, error) {
	next := make(map[string]cpuSample)
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 6)
dispatch:
	for i := range rows {
		if rows[i].State != "running" && rows[i].State != "paused" {
			continue
		}
		select {
		case <-ctx.Done():
			break dispatch
		case slots <- struct{}{}:
		}
		wg.Add(1)
		go func(row *Container) {
			defer wg.Done()
			defer func() { <-slots }()
			m, baseline, err := sample(row.ID, (*history)[row.ID])
			if err != nil {
				row.Metrics.Error = err.Error()
				return
			}
			row.Metrics = m
			mu.Lock()
			next[row.ID] = baseline
			mu.Unlock()
		}(&rows[i])
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	*history = next
	return rows, nil
}
