package reviewer

// brute.go 是独立小模型：用最朴素的方式穷举时间相等时的有效安排，
// 与引擎的分组枚举实现互相独立（独立的事件收集、排列生成与重放逻辑），
// 用于交叉验证主引擎在等时事件下的结论。

// BruteFindings 是暴力模型对某单位位置的输出：
// key 为 "<type>|<destructionID>"，值为 [成立排序数, 合法排序总数, 不可判定排序数]。
type BruteFindings map[string][3]int

// BruteReviewUnit 对批次内一个单位位置做独立穷举。
// 与 engine.reviewUnit 不共享任何辅助函数（仅复用类型定义）。
func BruteReviewUnit(ds *Dataset, batchID string, pos int) BruteFindings {
	out := BruteFindings{}

	// --- 独立收集证据 ---
	holder0, known0 := "", false
	for _, c := range ds.Custody {
		if c.BatchID == batchID {
			holder0, known0 = c.Custodian, true
		}
	}
	type bevent struct {
		time int
		kind int // 0=迁移 1=销毁 2=撤销
		idx  int
	}
	var events []bevent
	for i, r := range ds.Receipts {
		for _, ref := range r.Refs {
			if ref.Covers(batchID, pos) {
				events = append(events, bevent{r.Time, 0, i})
				break
			}
		}
	}
	// 结算确认：交叠只计一次（时间最早，其次 ID 最小）。
	settle := -1
	for i, d := range ds.Destructions {
		if d.BatchID != batchID || pos < d.Offset || pos >= d.Offset+d.Length {
			continue
		}
		if settle < 0 || d.Time < ds.Destructions[settle].Time ||
			(d.Time == ds.Destructions[settle].Time && d.ID < ds.Destructions[settle].ID) {
			settle = i
		}
	}
	if settle < 0 {
		return out
	}
	events = append(events, bevent{ds.Destructions[settle].Time, 1, settle})
	for i, m := range ds.Markers {
		if m.BatchID == batchID && m.RevokedAt != nil && m.Covers(batchID, pos) {
			events = append(events, bevent{*m.RevokedAt, 2, i})
		}
	}

	// --- 独立枚举：冒泡排序分组 + Heap 算法逐组排列 + 递归笛卡尔积 ---
	for i := 0; i < len(events); i++ {
		for j := i + 1; j < len(events); j++ {
			if events[j].time < events[i].time {
				events[i], events[j] = events[j], events[i]
			}
		}
	}
	var groups [][]bevent
	for _, ev := range events {
		if n := len(groups); n > 0 && groups[n-1][0].time == ev.time {
			groups[n-1] = append(groups[n-1], ev)
		} else {
			groups = append(groups, []bevent{ev})
		}
	}
	heapPerms := func(s []bevent) [][]bevent {
		var perms [][]bevent
		var gen func(k int)
		gen = func(k int) {
			if k <= 1 {
				perms = append(perms, append([]bevent(nil), s...))
				return
			}
			for i := 0; i < k; i++ {
				gen(k - 1)
				if k%2 == 0 {
					s[i], s[k-1] = s[k-1], s[i]
				} else {
					s[0], s[k-1] = s[k-1], s[0]
				}
			}
		}
		gen(len(s))
		return perms
	}
	perGroup := make([][][]bevent, len(groups))
	for i, g := range groups {
		perGroup[i] = heapPerms(g)
	}

	// --- 独立重放每种完整安排 ---
	// 预建两个结论键：即使没有任何合法排序，也能区分“无发现”与“证据矛盾”。
	rk0 := AnomalyRetentionViolation + "|" + ds.Destructions[settle].ID
	ck0 := AnomalyUnmigratedCopy + "|" + ds.Destructions[settle].ID
	out[rk0] = [3]int{}
	out[ck0] = [3]int{}
	totalLegal := 0
	var seq []bevent
	var walk func(g int)
	walk = func(g int) {
		if g == len(perGroup) {
			local := BruteFindings{} // 先记本地，非法安排的发现要丢弃
			holder, known := holder0, known0
			revoked := map[string]bool{}
			for _, ev := range seq {
				switch ev.kind {
				case 0:
					r := ds.Receipts[ev.idx]
					if known {
						if holder != r.From {
							return // 不合法安排：转让方当时不持有保管责任
						}
						holder = r.To
					}
				case 2:
					revoked[ds.Markers[ev.idx].ID] = true
				case 1:
					d := ds.Destructions[ev.idx]
					rk := AnomalyRetentionViolation + "|" + d.ID
					ck := AnomalyUnmigratedCopy + "|" + d.ID
					for _, m := range ds.Markers {
						if m.BatchID == batchID && m.Covers(batchID, pos) && !revoked[m.ID] &&
							m.Start <= d.Time && d.Time < m.End {
							v := local[rk]
							v[0]++
							local[rk] = v
							break
						}
					}
					v := local[ck]
					if !known {
						v[2]++
					} else if holder != d.ConfirmedBy {
						v[0]++
					}
					local[ck] = v
				}
			}
			totalLegal++
			for k, v := range local {
				acc := out[k]
				acc[0] += v[0]
				acc[2] += v[2]
				out[k] = acc
			}
			return
		}
		for _, p := range perGroup[g] {
			seq = append(seq, p...)
			walk(g + 1)
			seq = seq[:len(seq)-len(p)]
		}
	}
	walk(0)

	// 回填合法排序总数；无合法排序时 total 为 0（证据矛盾）。
	for k, v := range out {
		v[1] = totalLegal
		out[k] = v
	}
	if totalLegal == 0 {
		// 与主引擎一致：无保留令覆盖时不产生保留类缺证结论。
		hasMarker := false
		for _, m := range ds.Markers {
			if m.Covers(batchID, pos) {
				hasMarker = true
				break
			}
		}
		if !hasMarker {
			delete(out, rk0)
		}
	}
	return out
}

// BruteClassify 把暴力计数映射为与引擎一致的三分类。
func BruteClassify(f BruteFindings, typ, destID string) (class string, ok bool) {
	v, exists := f[typ+"|"+destID]
	if !exists {
		return "", false
	}
	total := v[1]
	if total == 0 {
		return ClassMissing, true // 无合法排序：证据矛盾
	}
	switch typ {
	case AnomalyRetentionViolation:
		if v[0] == 0 {
			return "", false
		}
		if v[0] == total {
			return ClassDefinite, true
		}
		return ClassReorder, true
	case AnomalyUnmigratedCopy:
		if v[0] == 0 && v[2] == 0 {
			return "", false
		}
		if v[2] > 0 {
			return ClassMissing, true
		}
		if v[0] == total {
			return ClassDefinite, true
		}
		return ClassReorder, true
	}
	return "", false
}
