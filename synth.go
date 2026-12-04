package reviewer

import (
	"fmt"
	"math/rand"
)

// Generate 确定性合成数据生成器：同一 seed 产出同一证据集。
// 只生成本地合成数据，用于离线复核与测试。
//
// 生成的场景覆盖：半次迁移（收据只引用批次的一部分）、禁期跨边界、
// 一张收据引用多个原批次、等时迁移（触发排序枚举）、保留令撤销、
// 彼此交叠的销毁确认。
func Generate(seed int64, nBatches int) *Dataset {
	rng := rand.New(rand.NewSource(seed))
	custodians := []string{"cust-a", "cust-b", "cust-c"}
	ds := &Dataset{}

	off := 0
	for i := 0; i < nBatches; i++ {
		length := 6 + rng.Intn(9) // 6..14
		id := fmt.Sprintf("batch-%02d", i)
		ds.Batches = append(ds.Batches, Batch{ID: id, MediumID: "medium-1", Offset: off, Length: length})
		ds.Custody = append(ds.Custody, CustodyRecord{BatchID: id, Custodian: custodians[rng.Intn(len(custodians))], Since: 0})
		off += length
	}

	pickBatch := func() Batch { return ds.Batches[rng.Intn(len(ds.Batches))] }

	// 迁移收据：一半概率只迁移批次的一段（半次迁移）；
	// 约 1/4 的收据引用两个原批次；时刻量化到小范围以制造等时事件。
	nReceipts := nBatches + rng.Intn(nBatches+1)
	for i := 0; i < nReceipts; i++ {
		from := custodians[rng.Intn(len(custodians))]
		to := custodians[rng.Intn(len(custodians))]
		for to == from {
			to = custodians[rng.Intn(len(custodians))]
		}
		r := Receipt{
			ID:   fmt.Sprintf("rcpt-%02d", i),
			From: from,
			To:   to,
			Time: 2 + rng.Intn(8), // 2..9，刻意密集以产生等时重叠
		}
		nRefs := 1
		if rng.Intn(4) == 0 {
			nRefs = 2 // 一份收据引用多个原批次
		}
		for k := 0; k < nRefs; k++ {
			b := pickBatch()
			start := 0
			length := b.Length
			if rng.Intn(2) == 0 { // 半次迁移
				start = rng.Intn(b.Length)
				length = 1 + rng.Intn(b.Length-start)
			}
			r.Refs = append(r.Refs, IntervalRef{BatchID: b.ID, Offset: start, Length: length})
		}
		ds.Receipts = append(ds.Receipts, r)
	}

	// 保留令：窗口常跨销毁时刻（禁期跨边界），部分带撤销时刻。
	nMarkers := nBatches/2 + 1
	for i := 0; i < nMarkers; i++ {
		b := pickBatch()
		m := RetentionMarker{
			ID:      fmt.Sprintf("hold-%02d", i),
			BatchID: b.ID,
			Offset:  rng.Intn(b.Length),
			Start:   1 + rng.Intn(4),
			End:     6 + rng.Intn(5),
		}
		m.Length = 1 + rng.Intn(b.Length-m.Offset)
		if rng.Intn(3) == 0 {
			rev := 3 + rng.Intn(6)
			m.RevokedAt = &rev
		}
		ds.Markers = append(ds.Markers, m)
	}

	// 销毁确认：部分彼此交叠（只计一次），确认人随机（制造未迁出副本场景）。
	nDest := nBatches + 1
	for i := 0; i < nDest; i++ {
		b := pickBatch()
		start := rng.Intn(b.Length)
		d := Destruction{
			ID:          fmt.Sprintf("dst-%02d", i),
			BatchID:     b.ID,
			Offset:      start,
			Length:      1 + rng.Intn(b.Length-start),
			Time:        2 + rng.Intn(8),
			ConfirmedBy: custodians[rng.Intn(len(custodians))],
		}
		ds.Destructions = append(ds.Destructions, d)
	}
	return ds
}
