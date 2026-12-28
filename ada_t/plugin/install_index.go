package plugin

// 安装索引的桌面只读视图(包层,批4 自 ada_t 根迁入:渲染旧层删除后
// 包层只剩本包清单/索引/信封校验与 lobe 主题令牌):index.json 的唯一写入方是 ada_go/platform/install,
// 桌面只读「哪些插件在安装期已经验签、信任等级是什么」,不再用 keyring 自己推 rank。
//
// 这里刻意只取桌面需要的字段(id/version/trust/signed/digest),不复制安装端
// 管理用的 dir/caps/installed;读取时忽略未知字段,新增字段不会让桌面解析失败。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// IndexFile 是安装根目录下的索引文件名(与 ada_go/platform/install 一致)。
const IndexFile = "index.json"

// TrustRecord 是一条安装期信任结论:trust 是签名密钥代表的等级,
// signed 表示安装期验签通过,digest 是安装期写入的组合摘要。
type TrustRecord struct {
	Trust  string
	Signed bool
	Digest string
}

type indexDoc struct {
	Entries []indexEntry `json:"entries"`
}

type indexEntry struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Trust   string `json:"trust"`
	Signed  bool   `json:"signed"`
	Digest  string `json:"digest,omitempty"`
}

// ReadInstallIndex 读取 root/index.json,返回按插件 id 索引的信任结论。
//
// found=false 表示该根没有安装索引(开发模式),调用方应按原策略处理并打一条日志;
// 同一 id 有多个版本时以索引里的最后一条为准(索引按 id+version 升序写出)。
func ReadInstallIndex(root string) (records map[string]TrustRecord, found bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, IndexFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("plugin: 读取安装索引 %s: %w", root, err)
	}
	var doc indexDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, true, fmt.Errorf("plugin: 安装索引 %s 损坏: %w", root, err)
	}
	records = make(map[string]TrustRecord, len(doc.Entries))
	for _, e := range doc.Entries {
		if e.ID == "" {
			continue
		}
		records[e.ID] = TrustRecord{Trust: e.Trust, Signed: e.Signed, Digest: e.Digest}
	}
	return records, true, nil
}
