package reviewer

import (
	"encoding/json"
	"fmt"
	"os"
)

// LoadDataset 从本地 JSON 文件读取证据集（只有本地合成数据，无网络访问）。
func LoadDataset(path string) (*Dataset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ds Dataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		return nil, fmt.Errorf("解析证据集 %s: %w", path, err)
	}
	return &ds, nil
}

// SaveDataset 把证据集写入本地 JSON 文件。
func SaveDataset(ds *Dataset, path string) error {
	raw, err := json.MarshalIndent(ds, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}
