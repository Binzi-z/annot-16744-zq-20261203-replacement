package reviewer

import (
	"reflect"
	"sort"
	"testing"
)

// 等时迁移链：A→B、B→C 同时刻，销毁也在同时刻。
// 结论依赖合法排序：destroy 在链前/链中/链后分别对应 A/B/C 持有。
func TestEqualTimeMigrationChain(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 4}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Receipts: []Receipt{
			{ID: "r1", From: "A", To: "B", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 4}}},
			{ID: "r2", From: "B", To: "C", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 4}}},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 4, Time: 5, ConfirmedBy: "B"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassReorder)
	if len(got) != 1 || got[0].Length != 4 {
		t.Fatalf("等时链应判为重排决定, 得到 %v", res.Anomalies)
	}
	want := []string{"cust:A", "cust:C"}
	if !reflect.DeepEqual(got[0].Sources, want) {
		t.Errorf("重排下来源应为 %v, 得到 %v", want, got[0].Sources)
	}
	if len(findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassDefinite)) != 0 {
		t.Errorf("不应存在必定违规结论")
	}
}

// 双迁移回流：A→B 与 B→A 同时刻。合法排序只有 A→B→A（先 B→A 不合法），
// 因此责任最终回到 A，结论是确定的。
func TestDoubleMigrationBackflow(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 10}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Receipts: []Receipt{
			{ID: "r1", From: "A", To: "B", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 10}}},
			{ID: "r2", From: "B", To: "A", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 10}}},
		},
		Destructions: []Destruction{
			{ID: "d-byB", BatchID: "b1", Offset: 0, Length: 5, Time: 6, ConfirmedBy: "B"},
			{ID: "d-byA", BatchID: "b1", Offset: 5, Length: 5, Time: 6, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	got := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassDefinite)
	if len(got) != 1 || got[0].Offset != 0 || got[0].Length != 5 {
		t.Fatalf("回流后责任在 A, B 确认的前半段应必定违规, 得到 %v", res.Anomalies)
	}
	if !reflect.DeepEqual(got[0].Sources, []string{"cust:A"}) {
		t.Errorf("责任来源应为 cust:A, 得到 %v", got[0].Sources)
	}
	if got[0].SettledBy != "d-byB" {
		t.Errorf("应由 d-byB 结算, 得到 %s", got[0].SettledBy)
	}
}

// 保留令撤销与销毁等时交错：撤销先则合法，销毁先则违规 → 重排决定；
// 撤销前的销毁必定违规；撤销后的销毁无异常。
func TestRevocationInterleaving(t *testing.T) {
	rev := 5
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 3}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Markers: []RetentionMarker{
			{ID: "h1", BatchID: "b1", Offset: 0, Length: 3, Start: 0, End: 10, RevokedAt: &rev},
		},
		Destructions: []Destruction{
			{ID: "d-same", BatchID: "b1", Offset: 0, Length: 1, Time: 5, ConfirmedBy: "A"},
			{ID: "d-before", BatchID: "b1", Offset: 1, Length: 1, Time: 4, ConfirmedBy: "A"},
			{ID: "d-after", BatchID: "b1", Offset: 2, Length: 1, Time: 6, ConfirmedBy: "A"},
		},
	}
	res := Review(ds, nil)
	if got := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassReorder); len(got) != 1 || got[0].Offset != 0 {
		t.Fatalf("与撤销等时的销毁应判重排决定, 得到 %v", res.Anomalies)
	}
	if got := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassDefinite); len(got) != 1 || got[0].Offset != 1 {
		t.Fatalf("撤销前的销毁应必定违规, 得到 %v", res.Anomalies)
	}
	for _, a := range res.Anomalies {
		if a.Offset == 2 {
			t.Errorf("撤销后的销毁不应有异常: %v", a)
		}
	}
}

// 确定区间与最小证明：等时事件下仍在所有合法排序成立的异常为 definite，
// 其最小证明不可再约减。
func TestCertainIntervalsAndMinimalProof(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 10}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Receipts: []Receipt{
			{ID: "r1", From: "A", To: "B", Time: 5, Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 5}}},
		},
		Markers: []RetentionMarker{
			{ID: "h1", BatchID: "b1", Offset: 0, Length: 10, Start: 0, End: 10},
		},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 10, Time: 5, ConfirmedBy: "B"},
		},
	}
	res := Review(ds, nil)

	// 保留违规与迁移排序无关：全段必定违规（按责任来源分成两段，
	// [0,5) 在不同排序下持有方不同，[5,10) 持有方恒为 A）。
	ret := findAnomalies(res, "b1", AnomalyRetentionViolation, ClassDefinite)
	if len(ret) != 2 || ret[0].Offset != 0 || ret[0].Length != 5 || ret[1].Offset != 5 || ret[1].Length != 5 {
		t.Fatalf("保留违规应在所有排序下成立并覆盖全段: %v", res.Anomalies)
	}
	// 最小证明只需保留令与销毁确认，不需要保管记录与收据。
	wantProof := []string{DestructionEvidenceID("d1"), MarkerEvidenceID("h1")}
	for _, a := range ret {
		if !reflect.DeepEqual(a.Proof, wantProof) {
			t.Errorf("最小证明应为 %v, 得到 %v", wantProof, a.Proof)
		}
	}
	assertProofIrredundant(t, ds, "b1", 0, AnomalyRetentionViolation, "d1", ret[0].Proof)

	// 未迁出副本：后半段未迁移，必定违规；前半段等时 → 重排决定。
	unmDef := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassDefinite)
	if len(unmDef) != 1 || unmDef[0].Offset != 5 || unmDef[0].Length != 5 {
		t.Fatalf("[5,10) 未迁出应必定违规: %v", res.Anomalies)
	}
	assertProofIrredundant(t, ds, "b1", 5, AnomalyUnmigratedCopy, "d1", unmDef[0].Proof)
	unmRe := findAnomalies(res, "b1", AnomalyUnmigratedCopy, ClassReorder)
	if len(unmRe) != 1 || unmRe[0].Offset != 0 || unmRe[0].Length != 5 {
		t.Fatalf("[0,5) 等时迁移应判重排决定: %v", res.Anomalies)
	}
}

// assertProofIrredundant 验证证明极小：去掉任何一项后结论不再是 definite。
func assertProofIrredundant(t *testing.T, ds *Dataset, batchID string, pos int, typ, destID string, proof []string) {
	t.Helper()
	if len(proof) == 0 {
		t.Fatalf("definite 结论的证明不能为空")
	}
	e := buildEngine(ds, nil)
	b := e.batchByID[batchID]
	cands := e.coveringEvidence(b, pos)
	for _, p := range proof {
		keep := map[string]bool{}
		for _, q := range proof {
			if q != p {
				keep[q] = true
			}
		}
		drop := map[string]bool{}
		for _, c := range cands {
			if !keep[c] {
				drop[c] = true
			}
		}
		sub := buildEngine(ds, drop)
		ures := sub.reviewUnit(b, pos)
		for _, got := range ures.classify() {
			if got.typ == typ && got.destID == destID && got.class == ClassDefinite {
				t.Errorf("去掉 %s 后结论仍为 definite, 证明不是极小的", p)
			}
		}
	}
}

// 独立小模型交叉验证：随机合成数据上，主引擎与暴力枚举的分类必须一致。
func TestBruteForceCrossCheck(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		ds := Generate(seed, 3)
		e := buildEngine(ds, nil)
		for _, b := range ds.Batches {
			for pos := 0; pos < b.Length; pos++ {
				res := e.reviewUnit(b, pos)
				if res.overflow {
					continue // 引擎主动降级的单位不参与比对
				}
				engineClass := map[string]string{}
				for _, f := range res.classify() {
					engineClass[f.typ] = f.class
				}
				bf := BruteReviewUnit(ds, b.ID, pos)
				for _, typ := range []string{AnomalyRetentionViolation, AnomalyUnmigratedCopy} {
					bClass, bOK := BruteClassify(bf, typ, res.settlingID)
					eClass, eOK := engineClass[typ]
					if bOK != eOK || (bOK && bClass != eClass) {
						t.Fatalf("seed=%d %s pos=%d type=%s: 引擎(%s,%v) 暴力(%s,%v) 不一致",
							seed, b.ID, pos, typ, eClass, eOK, bClass, bOK)
					}
				}
			}
		}
	}
}

// 区间差分原语测试。
func TestIntervalSubtract(t *testing.T) {
	cases := []struct {
		a, b, want []Interval
	}{
		{[]Interval{{0, 10}}, []Interval{{3, 4}}, []Interval{{0, 3}, {7, 3}}},
		{[]Interval{{0, 5}}, []Interval{{0, 5}}, nil},
		{[]Interval{{0, 5}}, []Interval{{6, 2}}, []Interval{{0, 5}}},
		{[]Interval{{0, 3}, {5, 3}}, []Interval{{2, 4}}, []Interval{{0, 2}, {6, 2}}},
	}
	for i, c := range cases {
		got := subtractIntervals(normalizeIntervals(c.a), normalizeIntervals(c.b))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: 得到 %v, 期望 %v", i, got, c.want)
		}
	}
}

func sortedStrings(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}
