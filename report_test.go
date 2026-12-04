package reviewer

import (
	"errors"
	"reflect"
	"testing"
)

// 证据晚到：生成对原结论的差异报告，首次意见不被覆盖。
func TestLateEvidenceAmendment(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 8}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 8, Time: 5, ConfirmedBy: "A"},
		},
	}
	store := NewStore()
	first := Review(ds, nil)
	if err := store.Issue(Report{ID: "monthly-1", Anomalies: first.Anomalies, Gaps: first.Gaps}); err != nil {
		t.Fatal(err)
	}

	// 晚到的保留令：处置区间与禁期重叠，原“无异常”结论被推翻。
	late := *ds
	late.Markers = append([]RetentionMarker(nil), ds.Markers...)
	late.Markers = append(late.Markers, RetentionMarker{
		ID: "h-late", BatchID: "b1", Offset: 2, Length: 4, Start: 0, End: 10,
	})
	second := Review(&late, nil)
	amend, err := store.Amend("monthly-1", "monthly-1-r1", second)
	if err != nil {
		t.Fatal(err)
	}
	if amend.Supersedes != "monthly-1" || amend.Diff == nil || amend.Diff.BaseID != "monthly-1" {
		t.Fatalf("修订报告应引用原报告: %+v", amend)
	}
	if len(amend.Diff.Added) != 1 || amend.Diff.Added[0].Offset != 2 || amend.Diff.Added[0].Length != 4 {
		t.Fatalf("差异应恰好是晚到保留令覆盖的 [2,6): %+v", amend.Diff.Added)
	}
	if len(amend.Diff.Removed) != 0 {
		t.Errorf("不应有消失的异常: %+v", amend.Diff.Removed)
	}

	// 首次意见保持原样。
	orig, ok := store.Get("monthly-1")
	if !ok {
		t.Fatal("原报告丢失")
	}
	if len(orig.Anomalies) != 0 {
		t.Errorf("原报告被篡改: %+v", orig.Anomalies)
	}
	if got := store.History(); !reflect.DeepEqual(got, []string{"monthly-1", "monthly-1-r1"}) {
		t.Errorf("历史顺序应为两份报告, 得到 %v", got)
	}

	// 任何调整都不能覆写已经签出的历史报告。
	if err := store.Issue(Report{ID: "monthly-1"}); !errors.Is(err, ErrReportExists) {
		t.Errorf("覆写已签出报告应返回 ErrReportExists, 得到 %v", err)
	}
}

// 证据晚到也可能使异常消失（例如晚到的收据证明责任已转移）。
func TestLateEvidenceRemoval(t *testing.T) {
	ds := &Dataset{
		Batches: []Batch{{ID: "b1", MediumID: "m", Offset: 0, Length: 6}},
		Custody: []CustodyRecord{{BatchID: "b1", Custodian: "A", Since: 0}},
		Destructions: []Destruction{
			{ID: "d1", BatchID: "b1", Offset: 0, Length: 6, Time: 5, ConfirmedBy: "B"},
		},
	}
	store := NewStore()
	first := Review(ds, nil) // B 确认销毁但责任在 A：未迁出副本异常
	if err := store.Issue(Report{ID: "r1", Anomalies: first.Anomalies}); err != nil {
		t.Fatal(err)
	}
	if len(first.Anomalies) == 0 {
		t.Fatal("前置条件: 首报应含未迁出副本异常")
	}

	late := *ds
	late.Receipts = append([]Receipt(nil), ds.Receipts...)
	late.Receipts = append(late.Receipts, Receipt{
		ID: "r-late", From: "A", To: "B", Time: 3,
		Refs: []IntervalRef{{BatchID: "b1", Offset: 0, Length: 6}},
	})
	second := Review(&late, nil)
	amend, err := store.Amend("r1", "r1-r1", second)
	if err != nil {
		t.Fatal(err)
	}
	if len(amend.Diff.Removed) != 1 || amend.Diff.Removed[0].Length != 6 {
		t.Fatalf("晚到收据应使整段异常消失: %+v", amend.Diff.Removed)
	}
	if len(amend.Diff.Added) != 0 {
		t.Errorf("不应有新增异常: %+v", amend.Diff.Added)
	}
}

// 数据集 JSON 往返。
func TestDatasetRoundTrip(t *testing.T) {
	ds := Generate(99, 4)
	path := t.TempDir() + "/ds.json"
	if err := SaveDataset(ds, path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadDataset(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(Review(ds, nil), Review(loaded, nil)) {
		t.Errorf("JSON 往返后复核结果不一致")
	}
}
