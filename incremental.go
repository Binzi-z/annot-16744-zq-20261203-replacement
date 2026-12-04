package reviewer

import "sort"

// IncReport 大规模场景下单个收据变动的增量复核报告。
type IncReport struct {
	BatchesRead []string  `json:"batches_read"` // 实际读到的批次
	Breakpoints int       `json:"breakpoints"`  // 实际读到的断点数
	Added       []Anomaly `json:"added"`        // 异常集合新增（区间差分压缩后）
	Removed     []Anomaly `json:"removed"`      // 异常集合减少（区间差分压缩后）
}

// anomalySig 异常除区间外的签名；签名相同的相邻区间在差分前先行压缩。
func anomalySig(a Anomaly) string {
	s := a.BatchID + "|" + a.Type + "|" + a.Class + "|" + a.SettledBy + "|"
	for _, src := range a.Sources {
		s += src + ","
	}
	return s
}

// diffAnomalies 用区间差分压缩 before→after 的实际变化量。
func diffAnomalies(before, after []Anomaly) (added, removed []Anomaly) {
	collect := func(list []Anomaly) map[string][]Interval {
		m := map[string][]Interval{}
		for _, a := range list {
			m[anomalySig(a)] = append(m[anomalySig(a)], Interval{Start: a.Offset, Len: a.Length})
		}
		for k := range m {
			m[k] = normalizeIntervals(m[k])
		}
		return m
	}
	bm, am := collect(before), collect(after)
	lookup := func(sig string, list []Anomaly) Anomaly {
		for _, a := range list {
			if anomalySig(a) == sig {
				return a
			}
		}
		return Anomaly{}
	}
	sigs := map[string]bool{}
	for k := range bm {
		sigs[k] = true
	}
	for k := range am {
		sigs[k] = true
	}
	var keys []string
	for k := range sigs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, iv := range subtractIntervals(am[k], bm[k]) {
			a := lookup(k, after)
			a.Offset, a.Length = iv.Start, iv.Len
			added = append(added, a)
		}
		for _, iv := range subtractIntervals(bm[k], am[k]) {
			a := lookup(k, before)
			a.Offset, a.Length = iv.Start, iv.Len
			removed = append(removed, a)
		}
	}
	return added, removed
}

// ApplyReceiptChange 变动单个收据（updated 为 nil 表示撤销该收据；
// receiptID 不存在表示新增），只重读受影响的批次，报告实际读到的
// 批次、断点数及异常集合变化。ds 被就地更新。
func ApplyReceiptChange(ds *Dataset, receiptID string, updated *Receipt) IncReport {
	affected := map[string]bool{}
	oldIdx := -1
	for i, r := range ds.Receipts {
		if r.ID == receiptID {
			oldIdx = i
			for _, ref := range r.Refs {
				affected[ref.BatchID] = true
			}
		}
	}
	if updated != nil {
		for _, ref := range updated.Refs {
			affected[ref.BatchID] = true
		}
	}
	batches := make([]string, 0, len(affected))
	for id := range affected {
		batches = append(batches, id)
	}
	sort.Strings(batches)

	before := Review(ds, batches)

	switch {
	case updated == nil && oldIdx >= 0:
		ds.Receipts = append(ds.Receipts[:oldIdx], ds.Receipts[oldIdx+1:]...)
	case updated != nil && oldIdx >= 0:
		ds.Receipts[oldIdx] = *updated
	case updated != nil:
		ds.Receipts = append(ds.Receipts, *updated)
	}

	after := Review(ds, batches)
	added, removed := diffAnomalies(before.Anomalies, after.Anomalies)
	return IncReport{
		BatchesRead: batches,
		Breakpoints: after.Breakpoints,
		Added:       added,
		Removed:     removed,
	}
}
