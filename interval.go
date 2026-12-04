package reviewer

import "sort"

// Interval 批次内半开区间 [Start, Start+Len)。
type Interval struct {
	Start int `json:"start"`
	Len   int `json:"len"`
}

// compressPositions 把有序单位位置列表压缩为最大连续区间（区间差分压缩的基础操作）。
func compressPositions(pos []int) []Interval {
	if len(pos) == 0 {
		return nil
	}
	sort.Ints(pos)
	out := []Interval{{Start: pos[0], Len: 1}}
	for _, p := range pos[1:] {
		last := &out[len(out)-1]
		if p == last.Start+last.Len {
			last.Len++
		} else {
			out = append(out, Interval{Start: p, Len: 1})
		}
	}
	return out
}

// normalizeIntervals 合并重叠或相邻的区间，返回有序不相交列表。
func normalizeIntervals(in []Interval) []Interval {
	if len(in) == 0 {
		return nil
	}
	s := append([]Interval(nil), in...)
	sort.Slice(s, func(i, j int) bool { return s[i].Start < s[j].Start })
	out := []Interval{s[0]}
	for _, iv := range s[1:] {
		last := &out[len(out)-1]
		if iv.Start <= last.Start+last.Len {
			if end := iv.Start + iv.Len; end > last.Start+last.Len {
				last.Len = end - last.Start
			}
		} else {
			out = append(out, iv)
		}
	}
	return out
}

// subtractIntervals 计算 a \ b（两者均须已规范化），用于区间差分压缩实际变化量。
func subtractIntervals(a, b []Interval) []Interval {
	var out []Interval
	i := 0
	for _, av := range a {
		cur := av
		for i < len(b) && b[i].Start+b[i].Len <= cur.Start {
			i++
		}
		j := i
		for j < len(b) && b[j].Start < cur.Start+cur.Len {
			bv := b[j]
			if bv.Start > cur.Start {
				out = append(out, Interval{Start: cur.Start, Len: bv.Start - cur.Start})
			}
			if bv.Start+bv.Len >= cur.Start+cur.Len {
				cur.Len = 0
				break
			}
			newStart := bv.Start + bv.Len
			cur = Interval{Start: newStart, Len: cur.Start + cur.Len - newStart}
			j++
		}
		if cur.Len > 0 {
			out = append(out, cur)
		}
	}
	return out
}
