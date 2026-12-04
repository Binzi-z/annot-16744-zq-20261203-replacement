package reviewer

import (
	"fmt"
	"sort"
	"strings"
)

// maxOrderings 单个单位区间上允许穷举的合法排序上限。
// 超过上限时放弃“必定”结论，保守降级为 reorder_dependent。
const maxOrderings = 4096

// 事件种类（等时事件需要枚举所有合法排序）。
const (
	evReceipt = iota // 迁移收据生效
	evDestroy        // 销毁确认结算
	evRevoke         // 保留令撤销
)

type uevent struct {
	time int
	kind int
	idx  int // 在引擎索引数组中的下标（按 kind 区分）
}

// findingAgg 跨所有合法排序聚合某一发现的成立次数与责任来源。
type findingAgg struct {
	present     int // 成立的排序数
	undecidable int // 因缺证无法判定的排序数（保管方未知）
	sources     map[string]bool
}

type unitResult struct {
	orderings    int // 合法排序总数；0 表示证据自相矛盾
	overflow     bool
	settlingID   string // 结算该单位的销毁确认 ID（交叠确认只计一次）
	noCustody    bool
	hasMarker    bool                   // 有保留令覆盖该单位
	aggs         map[string]*findingAgg // key: "<type>|<destructionID>"
	inconsistent bool
}

func (u *unitResult) aggFor(key string) *findingAgg {
	a, ok := u.aggs[key]
	if !ok {
		a = &findingAgg{sources: map[string]bool{}}
		u.aggs[key] = a
	}
	return a
}

// engine 按批次建立证据索引；drop 中的证据 ID 视为不存在（用于最小证明）。
type engine struct {
	ds         *Dataset
	batchByID  map[string]Batch
	custody    map[string]CustodyRecord
	recByBatch map[string][]int
	dstByBatch map[string][]int
	mrkByBatch map[string][]int
	gaps       []string
}

func buildEngine(ds *Dataset, drop map[string]bool) *engine {
	e := &engine{
		ds:         ds,
		batchByID:  map[string]Batch{},
		custody:    map[string]CustodyRecord{},
		recByBatch: map[string][]int{},
		dstByBatch: map[string][]int{},
		mrkByBatch: map[string][]int{},
	}
	for _, b := range ds.Batches {
		if _, dup := e.batchByID[b.ID]; dup {
			e.gaps = append(e.gaps, fmt.Sprintf("批次 %s 重复定义", b.ID))
		}
		e.batchByID[b.ID] = b
	}
	for _, c := range ds.Custody {
		if drop[CustodyEvidenceID(c.BatchID)] {
			continue
		}
		if _, ok := e.batchByID[c.BatchID]; !ok {
			e.gaps = append(e.gaps, fmt.Sprintf("保管记录引用未知批次 %s", c.BatchID))
			continue
		}
		e.custody[c.BatchID] = c
	}
	for i, r := range ds.Receipts {
		if drop[ReceiptEvidenceID(r.ID)] {
			continue
		}
		seen := map[string]bool{} // 一张收据对同一批次只登记一次（可含多个引用区间）
		for _, ref := range r.Refs {
			if _, ok := e.batchByID[ref.BatchID]; !ok {
				e.gaps = append(e.gaps, fmt.Sprintf("收据 %s 引用未知批次 %s", r.ID, ref.BatchID))
				continue
			}
			if !seen[ref.BatchID] {
				seen[ref.BatchID] = true
				e.recByBatch[ref.BatchID] = append(e.recByBatch[ref.BatchID], i)
			}
		}
	}
	for i, m := range ds.Markers {
		if drop[MarkerEvidenceID(m.ID)] {
			continue
		}
		if _, ok := e.batchByID[m.BatchID]; !ok {
			e.gaps = append(e.gaps, fmt.Sprintf("保留令 %s 引用未知批次 %s", m.ID, m.BatchID))
			continue
		}
		e.mrkByBatch[m.BatchID] = append(e.mrkByBatch[m.BatchID], i)
	}
	for i, d := range ds.Destructions {
		if drop[DestructionEvidenceID(d.ID)] {
			continue
		}
		if _, ok := e.batchByID[d.BatchID]; !ok {
			e.gaps = append(e.gaps, fmt.Sprintf("销毁确认 %s 引用未知批次 %s", d.ID, d.BatchID))
			continue
		}
		e.dstByBatch[d.BatchID] = append(e.dstByBatch[d.BatchID], i)
	}
	return e
}

// settlingDestruction 在覆盖 pos 的销毁确认中选结算者：
// 时间最早者优先，并列取 ID 字典序最小者——彼此交叠的确认只计一次。
func (e *engine) settlingDestruction(batchID string, pos int) (int, bool) {
	best := -1
	for _, i := range e.dstByBatch[batchID] {
		d := e.ds.Destructions[i]
		if pos < d.Offset || pos >= d.Offset+d.Length {
			continue
		}
		if best < 0 || d.Time < e.ds.Destructions[best].Time ||
			(d.Time == e.ds.Destructions[best].Time && d.ID < e.ds.Destructions[best].ID) {
			best = i
		}
	}
	return best, best >= 0
}

// reviewUnit 对批次内一个单位位置做穷举复核：
// 枚举等时事件的所有排列，过滤不合法排序（收据 From 必须当时持有保管责任），
// 在每种合法排序下重放事件并记录发现。
func (e *engine) reviewUnit(b Batch, pos int) unitResult {
	res := unitResult{aggs: map[string]*findingAgg{}}
	di, ok := e.settlingDestruction(b.ID, pos)
	if !ok {
		res.orderings = 1
		return res // 该单位无处置行为
	}
	res.settlingID = e.ds.Destructions[di].ID

	var events []uevent
	for _, i := range e.recByBatch[b.ID] {
		for _, ref := range e.ds.Receipts[i].Refs {
			if ref.Covers(b.ID, pos) {
				events = append(events, uevent{time: e.ds.Receipts[i].Time, kind: evReceipt, idx: i})
				break
			}
		}
	}
	events = append(events, uevent{time: e.ds.Destructions[di].Time, kind: evDestroy, idx: di})
	for _, i := range e.mrkByBatch[b.ID] {
		m := e.ds.Markers[i]
		if m.Covers(b.ID, pos) {
			res.hasMarker = true
			if m.RevokedAt != nil {
				events = append(events, uevent{time: *m.RevokedAt, kind: evRevoke, idx: i})
			}
		}
	}

	// 按时刻分组；组间先后固定，组内枚举全部排列。
	sort.Slice(events, func(i, j int) bool { return events[i].time < events[j].time })
	var groups [][]uevent
	for _, ev := range events {
		if n := len(groups); n > 0 && groups[n-1][0].time == ev.time {
			groups[n-1] = append(groups[n-1], ev)
		} else {
			groups = append(groups, []uevent{ev})
		}
	}

	_, known0 := e.custody[b.ID]
	res.noCustody = !known0

	var ordering []uevent
	var walk func(g int)
	walk = func(g int) {
		if res.overflow {
			return
		}
		if g == len(groups) {
			res.orderings += e.replay(b, pos, ordering, &res)
			if res.orderings > maxOrderings {
				res.overflow = true
			}
			return
		}
		perm := append([]uevent(nil), groups[g]...)
		permute(perm, 0, func() {
			ordering = append(ordering, perm...)
			walk(g + 1)
			ordering = ordering[:len(ordering)-len(perm)]
		})
	}
	walk(0)
	if res.orderings == 0 {
		res.inconsistent = true
	}
	return res
}

// permute 对 s 的 [i, len) 后缀枚举全部排列，每个排列调用一次 f。
func permute(s []uevent, i int, f func()) {
	if i == len(s)-1 {
		f()
		return
	}
	for j := i; j < len(s); j++ {
		s[i], s[j] = s[j], s[i]
		permute(s, i+1, f)
		s[i], s[j] = s[j], s[i]
	}
}

// replay 在一种事件排序下重放，返回该排序是否合法。
// 发现先记入本地聚合，只有合法排序才合并进 res——
// 不合法排序（转让方当时不持有保管责任）不得污染结论。
func (e *engine) replay(b Batch, pos int, ordering []uevent, res *unitResult) int {
	local := map[string]*findingAgg{}
	aggFor := func(key string) *findingAgg {
		a, ok := local[key]
		if !ok {
			a = &findingAgg{sources: map[string]bool{}}
			local[key] = a
		}
		return a
	}
	holder := ""
	known := false
	if c, ok := e.custody[b.ID]; ok {
		holder, known = c.Custodian, true
	}
	revoked := map[string]bool{}
	for _, ev := range ordering {
		switch ev.kind {
		case evReceipt:
			r := e.ds.Receipts[ev.idx]
			if known {
				if holder != r.From {
					return 0 // 不合法排序：转让方当时并不持有保管责任
				}
				holder = r.To
			}
			// 保管方未知时收据无法核验，保持未知（缺证）
		case evRevoke:
			revoked[e.ds.Markers[ev.idx].ID] = true
		case evDestroy:
			d := e.ds.Destructions[ev.idx]
			// 保留标记与处置区间重叠？一个批次可同时被多个保留令覆盖，
			// 任一生效即构成一次违规（每种排序只计一次），来源并列。
			violated := false
			var markIDs []string
			for _, mi := range e.mrkByBatch[b.ID] {
				m := e.ds.Markers[mi]
				if !m.Covers(b.ID, pos) || revoked[m.ID] {
					continue
				}
				if m.Start <= d.Time && d.Time < m.End {
					violated = true
					markIDs = append(markIDs, m.ID)
				}
			}
			if violated {
				a := aggFor(AnomalyRetentionViolation + "|" + d.ID)
				a.present++
				for _, id := range markIDs {
					a.sources["marker:"+id] = true
				}
				if known {
					a.sources["cust:"+holder] = true
				}
			}
			// 尚有未迁出的副本？确认人必须当时持有保管责任。
			a := aggFor(AnomalyUnmigratedCopy + "|" + d.ID)
			if !known {
				a.undecidable++
			} else if holder != d.ConfirmedBy {
				a.present++
				a.sources["cust:"+holder] = true
			}
		}
	}
	for key, a := range local {
		dst := res.aggFor(key)
		dst.present += a.present
		dst.undecidable += a.undecidable
		for s := range a.sources {
			dst.sources[s] = true
		}
	}
	return 1
}

// unitFinding 一个单位区间上的分类结论。
type unitFinding struct {
	typ     string
	destID  string
	class   string
	sources []string
}

// classify 把跨排序的聚合计数映射为三分类结论。
func (res *unitResult) classify() []unitFinding {
	if res.settlingID == "" {
		return nil
	}
	if res.inconsistent {
		// 证据矛盾（无任何合法排序）：处置结论不可考；
		// 有保留令覆盖时保留结论同样不可考。
		out := []unitFinding{
			{typ: AnomalyUnmigratedCopy, destID: res.settlingID,
				class: ClassMissing, sources: []string{"inconsistent-evidence"}},
		}
		if res.hasMarker {
			out = append(out, unitFinding{typ: AnomalyRetentionViolation, destID: res.settlingID,
				class: ClassMissing, sources: []string{"inconsistent-evidence"}})
		}
		return out
	}
	var out []unitFinding
	for key, a := range res.aggs {
		parts := strings.SplitN(key, "|", 2)
		typ := parts[0]
		f := unitFinding{typ: typ, destID: parts[1]}
		switch typ {
		case AnomalyRetentionViolation:
			if a.present == 0 {
				continue
			}
			if a.present == res.orderings && !res.overflow {
				f.class = ClassDefinite
			} else {
				f.class = ClassReorder
			}
		case AnomalyUnmigratedCopy:
			if a.present == 0 && a.undecidable == 0 {
				continue
			}
			switch {
			case a.undecidable > 0:
				f.class = ClassMissing // 部分排序下保管方不可考：缺证
			case a.present == res.orderings && !res.overflow:
				f.class = ClassDefinite
			default:
				f.class = ClassReorder
			}
		}
		for s := range a.sources {
			f.sources = append(f.sources, s)
		}
		sort.Strings(f.sources)
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].typ != out[j].typ {
			return out[i].typ < out[j].typ
		}
		return out[i].destID < out[j].destID
	})
	return out
}

// coveringEvidence 列出与单位位置结论相关的全部候选证据 ID。
func (e *engine) coveringEvidence(b Batch, pos int) []string {
	var ids []string
	if _, ok := e.custody[b.ID]; ok {
		ids = append(ids, CustodyEvidenceID(b.ID))
	}
	for _, i := range e.recByBatch[b.ID] {
		for _, ref := range e.ds.Receipts[i].Refs {
			if ref.Covers(b.ID, pos) {
				ids = append(ids, ReceiptEvidenceID(e.ds.Receipts[i].ID))
				break
			}
		}
	}
	for _, i := range e.mrkByBatch[b.ID] {
		if e.ds.Markers[i].Covers(b.ID, pos) {
			ids = append(ids, MarkerEvidenceID(e.ds.Markers[i].ID))
		}
	}
	for _, i := range e.dstByBatch[b.ID] {
		d := e.ds.Destructions[i]
		if pos >= d.Offset && pos < d.Offset+d.Length {
			ids = append(ids, DestructionEvidenceID(d.ID))
		}
	}
	sort.Strings(ids)
	return ids
}

// minimalProof 对 definite 结论做贪心极小化：
// 逐个剔除候选证据，若结论仍为 definite 则该证据冗余。
// 返回的证据集合中去掉任何一项，结论都不再是“必定违规”。
func (e *engine) minimalProof(b Batch, pos int, f unitFinding) []string {
	cands := e.coveringEvidence(b, pos)
	proof := append([]string(nil), cands...)
	stillDefinite := func(keep []string) bool {
		keepSet := map[string]bool{}
		for _, k := range keep {
			keepSet[k] = true
		}
		drop := map[string]bool{}
		for _, c := range cands {
			if !keepSet[c] {
				drop[c] = true
			}
		}
		sub := buildEngine(e.ds, drop)
		res := sub.reviewUnit(b, pos)
		for _, got := range res.classify() {
			if got.typ == f.typ && got.destID == f.destID && got.class == ClassDefinite {
				return true
			}
		}
		return false
	}
	for _, c := range cands {
		trial := make([]string, 0, len(proof)-1)
		for _, p := range proof {
			if p != c {
				trial = append(trial, p)
			}
		}
		if stillDefinite(trial) {
			proof = trial
		}
	}
	return proof
}

// Result 一次复核的输出。
type Result struct {
	Anomalies   []Anomaly `json:"anomalies"`
	Gaps        []string  `json:"gaps"`
	Breakpoints int       `json:"breakpoints"` // 实际读到的断点（事件时刻）数
}

// Review 复核指定批次（batchIDs 为空则全部），按单位区间穷举并压缩为异常区间。
func Review(ds *Dataset, batchIDs []string) Result {
	e := buildEngine(ds, nil)
	want := map[string]bool{}
	for _, id := range batchIDs {
		want[id] = true
	}
	var batches []Batch
	for _, b := range ds.Batches {
		if len(want) == 0 || want[b.ID] {
			batches = append(batches, b)
		}
	}

	gapSeen := map[string]bool{}
	gaps := e.gaps
	addGap := func(s string) {
		if !gapSeen[s] {
			gapSeen[s] = true
			gaps = append(gaps, s)
		}
	}
	for _, g := range e.gaps {
		gapSeen[g] = true
	}

	breakpoints := map[int]bool{}
	var anomalies []Anomaly
	for _, b := range batches {
		if _, ok := e.custody[b.ID]; !ok && len(e.dstByBatch[b.ID]) > 0 {
			addGap(fmt.Sprintf("批次 %s 无保管记录，处置责任不可考", b.ID))
		}
		for _, i := range e.recByBatch[b.ID] {
			breakpoints[e.ds.Receipts[i].Time] = true
		}
		for _, i := range e.dstByBatch[b.ID] {
			breakpoints[e.ds.Destructions[i].Time] = true
		}
		for _, i := range e.mrkByBatch[b.ID] {
			if m := e.ds.Markers[i]; m.RevokedAt != nil {
				breakpoints[*m.RevokedAt] = true
			}
		}

		// 按单位穷举，把相同结论的相邻单位压缩为区间。
		type posKey struct {
			f    unitFinding
			poss []int
		}
		byFinding := map[string]*posKey{}
		var order []string
		for pos := 0; pos < b.Length; pos++ {
			res := e.reviewUnit(b, pos)
			if res.inconsistent {
				addGap(fmt.Sprintf("批次 %s 偏移 %d：证据矛盾，不存在合法排序", b.ID, pos))
			}
			for _, f := range res.classify() {
				key := f.typ + "|" + f.destID + "|" + f.class + "|" + strings.Join(f.sources, ",")
				pk, ok := byFinding[key]
				if !ok {
					pk = &posKey{f: f}
					byFinding[key] = pk
					order = append(order, key)
				}
				pk.poss = append(pk.poss, pos)
			}
		}
		sort.Strings(order)
		for _, key := range order {
			pk := byFinding[key]
			for _, iv := range compressPositions(pk.poss) {
				a := Anomaly{
					BatchID:   b.ID,
					Offset:    iv.Start,
					Length:    iv.Len,
					Type:      pk.f.typ,
					Class:     pk.f.class,
					SettledBy: pk.f.destID,
					Sources:   pk.f.sources,
				}
				if a.Class == ClassDefinite {
					a.Proof = e.minimalProof(b, iv.Start, pk.f)
				}
				anomalies = append(anomalies, a)
			}
		}
	}
	sort.Slice(anomalies, func(i, j int) bool {
		if anomalies[i].BatchID != anomalies[j].BatchID {
			return anomalies[i].BatchID < anomalies[j].BatchID
		}
		if anomalies[i].Offset != anomalies[j].Offset {
			return anomalies[i].Offset < anomalies[j].Offset
		}
		return anomalies[i].Type < anomalies[j].Type
	})
	sort.Strings(gaps)
	return Result{Anomalies: anomalies, Gaps: gaps, Breakpoints: len(breakpoints)}
}
