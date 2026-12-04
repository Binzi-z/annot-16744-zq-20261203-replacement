package reviewer

import (
	"reflect"
	"testing"
)

// findAnomaly 按批次/类型/类别查找异常区间。
func findAnomalies(res Result, batchID, typ, class string) []Anomaly {
	var out []Anomaly
	for _, a := range res.Anomalies {
		if a.BatchID == batchID && a.Type == typ && a.Class == class {
			out = append(out, a)
		}
	}
	return out
}

// 半次迁移：收据只迁出批次前半段，后半段销毁时责任仍在原保管方。
func TestHalfMigration(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 10}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Receipts: []Receipt{
			{ID: "r1", From: "A", To: "B", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 5}}},
		},
		Destructions: []Destruction{
			{ID: "d-ok", BatchID: "b1", Offset: 0, Length: 5, Time: 6, ConfirmedBy: "B"},
			{ID: "d-bad", BatchID: "b1", Offset: 5, Length: 5, Time: 6, ConfirmedBy: "B"},
		},
	}
	res := Review(ds, nil)
	if got := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassDefinite); len(got) != 1 {
		t.Fatalf("期望 1 条必定违规的未迁出副本异常, 得到 %v", res.Anomalies)
	} else {
		a := got[0]
		if a.Offset != 5 || a.Length != 5 {
			t.Errorf("异常区间应为 [5,10), 得到 [%d,%d)", a.Offset, a.Offset+a.Length)
		}
		if a.SettledBy != "d-bad" {
			t.Errorf("结算确认应为 d-bad, 得到 %s", a.SettledBy)
		}
		if !reflect.DeepEqual(a.Sources, []string{"cust:A"}) {
			t.Errorf("责任来源应为 cust:A, 得到 %v", a.Sources)
		}
		if len(a.Proof) == 0 {
			t.Errorf("必定违规应附最小证明")
		}
	}
	if got := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassReorder); len(got) != 0 {
		t.Errorf("不应有重排决定的异常: %v", got)
	}
}

// 禁期跨边界：保留令只覆盖批次中段，销毁全段时异常区间恰好是重叠部分。
func TestEmbargoCrossingBoundary(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 10}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Markers: []RetentionMarker{
			{ID: "h1", BatchID: "b1", Offset: 4, Length: 4, Start: 0, End: 10},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 10, Time: 5, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassDefinite)
	if len(got) != 1 || got[0].Offset != 4 || got[0].Length != 4 {
		t.Fatalf("禁期跨边界异常应恰好为 [4,8), 得到 %v", res.Anomalies)
	}
	if !contains(got[0].Sources, "marker:h1") {
		t.Errorf("责任来源应含 marker:h1, 得到 %v", got[0].Sources)
	}
}

// 一份收据引用多个原批次：两个批次的对应区间责任一并转移。
func TestMultiBatchReceipt(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{
			{ID: "b1", MediumID: "m", Offset: 0, Length: 6},
			{ID: "b2", MediumID: "m", Offset: 6, Length: 6},
		},
		Custody: []CustodyRecord{
			{BatchID: "b1", Custodian: "A", Since: 0},
			{BatchID: "b2", Custodian: "A", Since: 0},
		},
		Receipts: []Receipt{
			{ID: "r1", From: "A", To: "B", Time: 3, Refs: []IntervalRef{
				{BatchID: "b1", Offset: 0, Length: 6},
				{BatchID: "b2", Offset: 2, Length: 4},
			}},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 6, Time: 5, ConfirmedBy: "B"},
			{ID: "d2", BatchID: "b2", Offset: 0, Length: 6, Time: 5, ConfirmedBy: "B"},
		},
	}
	res := Review(ds, nil)
	if n := len(findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassDefinite)); n != 0 {
		t.Errorf("b1 已全段迁出, 不应有异常: %v", res.Anomalies)
	}
	got := findAnomalies(res, "b2", AnomalyUnmigratedCopy, ClassDefinite)
	if len(got) != 1 || got[0].Offset != 0 || got[0].Length != 2 {
		t.Fatalf("b2 仅 [0,2) 未迁出, 异常应为 [0,2), 得到 %v", res.Anomalies)
	}
}

// 彼此交叠的销毁确认只计一次：每个单位由最早的确认结算。
func TestOverlappingConfirmationsCountedOnce(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 12}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Markers: []RetentionMarker{
			{ID: "h1", BatchID: "b1", Offset: 0, Length: 12, Start: 0, End: 100},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 6, Time: 5, ConfirmedBy: "A"},
			{ID: "d2", BatchID: "b1", Offset: 3, Length: 6, Time: 6, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassDefinite)
	total := 0
	settled := map[string]int{}
	for _, a := range got {
		total += a.Length
		settled[a.SettledBy] += a.Length
	}
	if total != 9 {
		t.Fatalf("交叠确认只计一次: 并集长度应为 9, 得到 %d (%v)", total, got)
	}
	if settled["d1"] != 6 || settled["d2"] != 3 {
		t.Fatalf("[0,6) 应由 d1 结算, [6,9) 应由 d2 结算, 得到 %v", settled)
	}
}

// 缺证：无保管记录时处置结论为 missing_evidence。
func TestMissingEvidence(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 4}},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 4, Time: 5, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassMissing)
	if len(got) != 1 || got[0].Length != 4 {
		t.Fatalf("无保管记录应判缺证, 得到 %v", res.Anomalies)
	}
	if len(res.Gaps) == 0 {
		t.Errorf("应提示批次无保管记录")
	}
}

// 多个保留令同时覆盖一个批次：任一生效即违规，来源并列。
func TestMultipleHoldsOnSameBatch(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 6}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Markers: []RetentionMarker{
			{ID: "h1", BatchID: "b1", Offset: 0, Length: 6, Start: 0, End: 10},
			{ID: "h2", BatchID: "b1", Offset: 2, Length: 4, Start: 0, End: 10},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 6, Time: 5, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassDefinite)
	// [0,2) 仅 h1 覆盖；[2,6) h1+h2 同时覆盖。
	var single, double *Anomaly
	for i := range got {
		a := &got[i]
		if a.Offset == 0 && a.Length == 2 {
			single = a
		}
		if a.Offset == 2 && a.Length == 4 {
			double = a
		}
	}
	if single == nil || double == nil {
		t.Fatalf("应分成 [0,2) 与 [2,6) 两段, 得到 %v", got)
	}
	if !contains(double.Sources, "marker:h1") || !contains(double.Sources, "marker:h2") {
		t.Errorf("双保留令区间来源应含 h1 与 h2, 得到 %v", double.Sources)
	}
	if contains(single.Sources, "marker:h2") {
		t.Errorf("[0,2) 不应含 marker:h2, 得到 %v", single.Sources)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
