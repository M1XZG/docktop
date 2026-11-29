package ui

import (
	"time"

	"github.com/M1XZG/docktop/internal/engine"
)

const historyLimit = 120

type point struct {
	At                                                             time.Time
	CPU, Memory, Rx, Tx, Read, Write                               float64
	RxPackets, TxPackets, ReadOps, WriteOps, MajorFaults           float64
	CPUAvailable, MemoryAvailable, NetworkAvailable, DiskAvailable bool
}

type history struct {
	points []point
	last   engine.Metrics
}

func (h *history) add(m engine.Metrics) {
	if m.At.IsZero() || !m.At.After(h.last.At) {
		return
	}
	p := point{At: m.At, CPU: m.CPU, Memory: float64(m.Memory), CPUAvailable: m.CPUAvailable,
		MemoryAvailable: m.MemoryAvailable, DiskAvailable: m.DiskAvailable,
		NetworkAvailable: m.NetworkAvailable}
	seconds := m.At.Sub(h.last.At).Seconds()
	if !h.last.At.IsZero() {
		if m.NetworkAvailable && h.last.NetworkAvailable {
			p.Rx = engine.Rate(m.Rx, h.last.Rx, seconds)
			p.Tx = engine.Rate(m.Tx, h.last.Tx, seconds)
			p.RxPackets = engine.Rate(m.RxPackets, h.last.RxPackets, seconds)
			p.TxPackets = engine.Rate(m.TxPackets, h.last.TxPackets, seconds)
		}
		if m.OpsAvailable && h.last.OpsAvailable {
			p.ReadOps = engine.Rate(m.ReadOps, h.last.ReadOps, seconds)
			p.WriteOps = engine.Rate(m.WriteOps, h.last.WriteOps, seconds)
		}
		if m.FaultsAvailable && h.last.FaultsAvailable {
			p.MajorFaults = engine.Rate(m.MajorFaults, h.last.MajorFaults, seconds)
		}
		if m.DiskAvailable && h.last.DiskAvailable {
			p.Read = engine.Rate(m.Read, h.last.Read, seconds)
			p.Write = engine.Rate(m.Write, h.last.Write, seconds)
		}
	}
	h.points = append(h.points, p)
	if len(h.points) > historyLimit {
		h.points = h.points[len(h.points)-historyLimit:]
	}
	h.last = m
}

func (h *history) latest() point {
	if len(h.points) == 0 {
		return point{}
	}
	return h.points[len(h.points)-1]
}

func (h *history) series(field string) []float64 {
	s := make([]float64, len(h.points))
	for i, p := range h.points {
		switch field {
		case "cpu":
			s[i] = p.CPU
		case "memory":
			s[i] = p.Memory
		case "rx":
			s[i] = p.Rx
		case "tx":
			s[i] = p.Tx
		case "read":
			s[i] = p.Read
		case "write":
			s[i] = p.Write
		}
	}
	return s
}
