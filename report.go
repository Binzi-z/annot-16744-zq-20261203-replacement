package reviewer

import (
	"errors"
	"fmt"
	"sort"
)

// Report 一份签出的复核报告。签出后不可覆写；
// 证据晚到时只能以新报告（Supersedes 指向原报告）记录差异。
type Report struct {
	ID         string      `json:"id"`
	Anomalies  []Anomaly   `json:"anomalies"`
	Gaps       []string    `json:"gaps"`
	Supersedes string      `json:"supersedes,omitempty"`
	Diff       *ReportDiff `json:"diff,omitempty"` // 相对原结论的差异（仅修订报告）
}

// ReportDiff 晚到证据引起的结论差异。
type ReportDiff struct {
	BaseID  string    `json:"base_id"`
	Added   []Anomaly `json:"added"`
	Removed []Anomaly `json:"removed"`
}

// ErrReportExists 试图覆写已签出的历史报告时返回。
var ErrReportExists = errors.New("报告已签出，禁止覆写")

// Store 追加式报告存储：任何调整都不能覆写已经签出的历史报告。
type Store struct {
	reports map[string]Report
	order   []string
}

func NewStore() *Store {
	return &Store{reports: map[string]Report{}}
}

// Issue 签出报告。ID 已存在时拒绝——历史意见只能被修订报告引用，不能被覆盖。
func (s *Store) Issue(r Report) error {
	if _, ok := s.reports[r.ID]; ok {
		return fmt.Errorf("%w: %s", ErrReportExists, r.ID)
	}
	s.reports[r.ID] = r
	s.order = append(s.order, r.ID)
	return nil
}

// Get 读取历史报告（返回副本，调用方无法借此篡改存档）。
func (s *Store) Get(id string) (Report, bool) {
	r, ok := s.reports[id]
	if !ok {
		return Report{}, false
	}
	cp := r
	cp.Anomalies = append([]Anomaly(nil), r.Anomalies...)
	cp.Gaps = append([]string(nil), r.Gaps...)
	if r.Diff != nil {
		d := *r.Diff
		d.Added = append([]Anomaly(nil), r.Diff.Added...)
		d.Removed = append([]Anomaly(nil), r.Diff.Removed...)
		cp.Diff = &d
	}
	return cp, true
}

// History 按签出顺序返回报告 ID。
func (s *Store) History() []string {
	return append([]string(nil), s.order...)
}

// Amend 证据晚到：基于新证据集 res 生成对原报告 baseID 的差异，
// 以 newID 签出修订报告；原报告保持原样。
func (s *Store) Amend(baseID, newID string, res Result) (Report, error) {
	base, ok := s.reports[baseID]
	if !ok {
		return Report{}, fmt.Errorf("原报告不存在: %s", baseID)
	}
	added, removed := diffAnomalies(base.Anomalies, res.Anomalies)
	// 保持差异输出稳定有序。
	sort.Slice(added, func(i, j int) bool {
		return anomalySig(added[i])+fmt.Sprint(added[i].Offset) < anomalySig(added[j])+fmt.Sprint(added[j].Offset)
	})
	sort.Slice(removed, func(i, j int) bool {
		return anomalySig(removed[i])+fmt.Sprint(removed[i].Offset) < anomalySig(removed[j])+fmt.Sprint(removed[j].Offset)
	})
	r := Report{
		ID:         newID,
		Anomalies:  res.Anomalies,
		Gaps:       res.Gaps,
		Supersedes: baseID,
		Diff:       &ReportDiff{BaseID: baseID, Added: added, Removed: removed},
	}
	if err := s.Issue(r); err != nil {
		return Report{}, err
	}
	return r, nil
}
