package reviewer

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
)

// unitSet 把异常列表展开为 "签名@批次@位置" 集合，用于独立于 diffAnomalies 核对。
func unitSet(an []Anomaly) map[string]bool {
	out := map[string]bool{}
	for _, a := range an {
		sig := anomalySig(a)
		for p := a.Offset; p < a.Offset+a.Length; p++ {
			out[fmt.Sprintf("%s@%d", sig, p)] = true
		}
	}
	return out
}

func filterBatches(an []Anomaly, batches map[string]bool) []Anomaly {
	var out []Anomaly
	for _, a := range an {
		if batches[a.BatchID] {
			out = append(out, a)
		}
	}
	return out
}

// 大规模变动单个收据：报告实际读到的批次、断点数及异常集合变化，
// 且变化量与全量复核的差分一致，未受影响批次的结论不变。
func TestIncrementalReceiptChange(t *testing.T) {
	ds := Generate(42, 6)
	if len(ds.Receipts) < 2 {
		t.Skip("合成数据收据不足")
	}
	target := ds.Receipts[1]
	modified := target
	modified.Time += 3
	modified.Refs = append(modified.Refs, IntervalRef{BatchID: ds.Batches[0].ID, Offset: 0, Length: 2})

	affected := map[string]bool{}
	for _, ref := range target.Refs {
		affected[ref.BatchID] = true
	}
	for _, ref := range modified.Refs {
		affected[ref.BatchID] = true
	}

	before := Review(ds, nil)
	inc := ApplyReceiptChange(ds, target.ID, &modified)
	after := Review(ds, nil)

	// 实际读到的批次 = 旧引用 ∪ 新引用。
	var wantBatches []string
	for id := range affected {
		wantBatches = append(wantBatches, id)
	}
	sort.Strings(wantBatches)
	if !reflect.DeepEqual(inc.BatchesRead, wantBatches) {
		t.Errorf("实际读到批次应为 %v, 得到 %v", wantBatches, inc.BatchesRead)
	}
	if inc.Breakpoints != Review(ds, wantBatches).Breakpoints {
		t.Errorf("断点数与受影响批次复核结果不一致: %d", inc.Breakpoints)
	}

	// 异常集合变化 = 全量复核前后在受影响批次上的单位级差分。
	beforeU := unitSet(filterBatches(before.Anomalies, affected))
	afterU := unitSet(filterBatches(after.Anomalies, affected))
	wantAdded, wantRemoved := map[string]bool{}, map[string]bool{}
	for u := range afterU {
		if !beforeU[u] {
			wantAdded[u] = true
		}
	}
	for u := range beforeU {
		if !afterU[u] {
			wantRemoved[u] = true
		}
	}
	if got := unitSet(inc.Added); !reflect.DeepEqual(got, wantAdded) {
		t.Errorf("新增异常集合不符:\n got %v\nwant %v", got, wantAdded)
	}
	if got := unitSet(inc.Removed); !reflect.DeepEqual(got, wantRemoved) {
		t.Errorf("消失异常集合不符:\n got %v\nwant %v", got, wantRemoved)
	}

	// 未受影响批次的结论不变。
	unaffected := map[string]bool{}
	for _, b := range ds.Batches {
		if !affected[b.ID] {
			unaffected[b.ID] = true
		}
	}
	if !reflect.DeepEqual(filterBatches(before.Anomalies, unaffected), filterBatches(after.Anomalies, unaffected)) {
		t.Errorf("未受影响批次的异常集合发生变化")
	}
}

// 撤销单个收据同样只重读受影响批次。
func TestIncrementalReceiptRemoval(t *testing.T) {
	ds := Generate(7, 4)
	target := ds.Receipts[0]
	affected := map[string]bool{}
	for _, ref := range target.Refs {
		affected[ref.BatchID] = true
	}
	before := Review(ds, nil)
	inc := ApplyReceiptChange(ds, target.ID, nil)
	after := Review(ds, nil)
	for _, r := range ds.Receipts {
		if r.ID == target.ID {
			t.Fatalf("收据 %s 应已撤销", target.ID)
		}
	}
	if len(inc.BatchesRead) != len(affected) {
		t.Errorf("撤销后读到批次 %v, 期望 %d 个", inc.BatchesRead, len(affected))
	}
	// 撤销引起的变化同样要与全量复核差分一致。
	beforeU := unitSet(filterBatches(before.Anomalies, affected))
	afterU := unitSet(filterBatches(after.Anomalies, affected))
	wantRemoved := map[string]bool{}
	for u := range beforeU {
		if !afterU[u] {
			wantRemoved[u] = true
		}
	}
	if got := unitSet(inc.Removed); !reflect.DeepEqual(got, wantRemoved) {
		t.Errorf("撤销后的消失异常集合不符:\n got %v\nwant %v", got, wantRemoved)
	}
}
