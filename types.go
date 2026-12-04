// Package reviewer 实现合成档案介质的离线保留规则复核器。
//
// 输入证据：分段保管记录、迁移收据、法定保留模拟标记、销毁确认。
// 一个介质拆成若干带长度的记录批次；迁移收据只转移其引用区间的保管责任；
// 销毁确认按原始批次及区间结算，彼此交叠的确认只计一次（按时间最早者结算）。
//
// 处置结论分三类：
//   - ClassDefinite  必定违规：在所有合法证据排序下都成立；
//   - ClassReorder   由允许的证据重排决定：等时事件的不同合法排序结论不同；
//   - ClassMissing   缺证：保管链断裂或证据自相矛盾，无法定论。
package reviewer

// IntervalRef 指向某原始批次内的一段半开区间 [Offset, Offset+Length)。
type IntervalRef struct {
	BatchID string `json:"batch_id"`
	Offset  int    `json:"offset"`
	Length  int    `json:"length"`
}

// Covers 判断批次内位置 pos 是否落在区间内。
func (r IntervalRef) Covers(batchID string, pos int) bool {
	return r.BatchID == batchID && pos >= r.Offset && pos < r.Offset+r.Length
}

// Batch 介质拆分出的记录批次，位置为批次内偏移，单位为最小复核粒度。
type Batch struct {
	ID       string `json:"id"`
	MediumID string `json:"medium_id"`
	Offset   int    `json:"offset"` // 在介质内的起始偏移（仅展示用）
	Length   int    `json:"length"`
}

// CustodyRecord 分段保管记录：批次自 Since 时刻起由 Custodian 保管（初始责任来源）。
type CustodyRecord struct {
	BatchID   string `json:"batch_id"`
	Custodian string `json:"custodian"`
	Since     int    `json:"since"`
}

// Receipt 迁移收据：在 Time 时刻把 Refs 所指区间的保管责任从 From 转移给 To。
// 一张收据可以引用多个原批次；只有被引用的区间发生责任转移。
type Receipt struct {
	ID   string        `json:"id"`
	From string        `json:"from"`
	To   string        `json:"to"`
	Time int           `json:"time"`
	Refs []IntervalRef `json:"refs"`
}

// RetentionMarker 法定保留模拟标记（保留令）：
// 批次内 [Offset, Offset+Length) 在时刻区间 [Start, End) 内禁止处置。
// RevokedAt 非空表示保留令在该时刻被撤销；撤销与销毁等时时结论由排序决定。
// 一个批次可以同时被多个保留令覆盖。
type RetentionMarker struct {
	ID        string `json:"id"`
	BatchID   string `json:"batch_id"`
	Offset    int    `json:"offset"`
	Length    int    `json:"length"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	RevokedAt *int   `json:"revoked_at,omitempty"`
}

// Covers 判断批次内位置是否被保留令覆盖。
func (m RetentionMarker) Covers(batchID string, pos int) bool {
	return m.BatchID == batchID && pos >= m.Offset && pos < m.Offset+m.Length
}

// Destruction 销毁确认：ConfirmedBy 在 Time 时刻确认销毁原批次的
// [Offset, Offset+Offset+Length) 区间。彼此交叠的确认只计一次。
type Destruction struct {
	ID          string `json:"id"`
	BatchID     string `json:"batch_id"`
	Offset      int    `json:"offset"`
	Length      int    `json:"length"`
	Time        int    `json:"time"`
	ConfirmedBy string `json:"confirmed_by"`
}

// Dataset 一份完整的本地合成证据集。
type Dataset struct {
	Batches      []Batch           `json:"batches"`
	Custody      []CustodyRecord   `json:"custody"`
	Receipts     []Receipt         `json:"receipts"`
	Markers      []RetentionMarker `json:"markers"`
	Destructions []Destruction     `json:"destructions"`
}

// 异常类型。
const (
	// AnomalyRetentionViolation 处置区间与生效中的保留标记重叠。
	AnomalyRetentionViolation = "retention_violation"
	// AnomalyUnmigratedCopy 确认人并不持有该区间：尚有未迁出的副本，
	// 责任来源为当时实际持有保管责任的单位。
	AnomalyUnmigratedCopy = "unmigrated_copy"
)

// 结论分类。
const (
	ClassDefinite = "definite"          // 必定违规：所有合法排序下成立
	ClassReorder  = "reorder_dependent" // 由允许的证据重排决定
	ClassMissing  = "missing_evidence"  // 缺证：保管链断裂或证据矛盾
)

// Anomaly 一段压缩后的异常区间及其可证的责任来源。
type Anomaly struct {
	BatchID   string   `json:"batch_id"`
	Offset    int      `json:"offset"`
	Length    int      `json:"length"`
	Type      string   `json:"type"`
	Class     string   `json:"class"`
	SettledBy string   `json:"settled_by"`      // 结算该区间的销毁确认 ID
	Sources   []string `json:"sources"`         // 责任来源："cust:<保管方>" / "marker:<保留令 ID>"
	Proof     []string `json:"proof,omitempty"` // 最小证明（仅 definite）：证据 ID 列表
}

// 证据 ID 命名（用于 Proof 与增量剔除）。
func CustodyEvidenceID(batchID string) string { return "custody:" + batchID }
func ReceiptEvidenceID(id string) string      { return "receipt:" + id }
func MarkerEvidenceID(id string) string       { return "marker:" + id }
func DestructionEvidenceID(id string) string  { return "destruction:" + id }
