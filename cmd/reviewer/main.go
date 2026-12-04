// 离线复核器演示：生成合成证据 → 全量复核签出月报 → 单收据变动增量复核 →
// 晚到证据生成差异报告（不覆盖首次意见）。
package main

import (
	"fmt"
	"os"

	reviewer "example.com/feedback/task-16744"
)

func main() {
	seed := int64(20261205)
	ds := reviewer.Generate(seed, 6)
	if err := reviewer.SaveDataset(ds, "synthetic.json"); err != nil {
		fmt.Fprintln(os.Stderr, "保存合成数据失败:", err)
		os.Exit(1)
	}
	loaded, err := reviewer.LoadDataset("synthetic.json")
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取证据集失败:", err)
		os.Exit(1)
	}

	// 1. 全量复核并签出首份月报。
	res := reviewer.Review(loaded, nil)
	store := reviewer.NewStore()
	if err := store.Issue(reviewer.Report{ID: "monthly-2026-11", Anomalies: res.Anomalies, Gaps: res.Gaps}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("== 首次复核 ==\n断点数: %d, 异常区间: %d, 缺证提示: %d\n", res.Breakpoints, len(res.Anomalies), len(res.Gaps))
	for _, a := range res.Anomalies {
		fmt.Printf("  [%s] %s [%d,%d) %s 来源=%v 证明=%v\n",
			a.Class, a.BatchID, a.Offset, a.Offset+a.Length, a.Type, a.Sources, a.Proof)
	}

	// 2. 大规模场景：变动单个收据，只重读受影响批次。
	if len(loaded.Receipts) > 0 {
		r := loaded.Receipts[0]
		r.Time += 3 // 模拟收据时间被更正
		inc := reviewer.ApplyReceiptChange(loaded, r.ID, &r)
		fmt.Printf("\n== 单收据变动（%s）==\n实际读到批次: %v\n断点数: %d\n异常新增: %d, 异常消失: %d\n",
			r.ID, inc.BatchesRead, inc.Breakpoints, len(inc.Added), len(inc.Removed))
	}

	// 3. 证据晚到：追加一条销毁确认，生成对原结论的差异报告。
	late := *loaded
	late.Destructions = append(late.Destructions, reviewer.Destruction{
		ID: "dst-late", BatchID: late.Batches[0].ID, Offset: 0,
		Length: late.Batches[0].Length, Time: 5, ConfirmedBy: "cust-b",
	})
	res2 := reviewer.Review(&late, nil)
	amend, err := store.Amend("monthly-2026-11", "monthly-2026-11-r1", res2)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("\n== 晚到证据差异（%s → %s）==\n新增异常: %d, 消失异常: %d\n",
		amend.Diff.BaseID, amend.ID, len(amend.Diff.Added), len(amend.Diff.Removed))

	// 4. 历史报告不可覆写。
	orig, _ := store.Get("monthly-2026-11")
	fmt.Printf("原报告仍含 %d 条异常（未被覆盖）；历史: %v\n", len(orig.Anomalies), store.History())
	if err := store.Issue(reviewer.Report{ID: "monthly-2026-11"}); err != nil {
		fmt.Println("覆写被拒绝:", err)
	}
}
