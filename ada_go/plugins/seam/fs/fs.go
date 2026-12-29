// Package fs 是 `seam/fs` 的契约层:虚拟路径、读/写/编辑/列目录的类型与接口、
// 装饰器链与错误码;没有实现(实现属于 plugins/provider/*,策略属于 plugins/policy/*)。
//
// 契约来源:docs/seam-api-security.md §1、§3。
package fs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/chain"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// 错误码(seam-api-security §1.5)。
const (
	CodeDenied   seamerr.Code = "EDENIED"
	CodeNotFound seamerr.Code = "ENOENT"
	CodeIsDir    seamerr.Code = "EISDIR"
	CodeNotDir   seamerr.Code = "ENOTDIR"
	CodeConflict seamerr.Code = "ECONFLICT"
	CodeBinary   seamerr.Code = "EBINARY"
	CodeTooLarge seamerr.Code = "ETOOLARGE"
	CodeInvalid  seamerr.Code = "EINVALID"
	CodeProbe    seamerr.Code = "EPROBE"
)

// Path 是虚拟路径:/workspace/...、/tmp/...、/plugin/<id>/...。
//
// 宿主绝对路径不进插件代码:插件只能拿到 Path,真实路径由 provider 内部解析,
// 因此「构造一个原始 os.File」在类型层面就不可能。
type Path string

// Format 是读结果的格式。
type Format string

const (
	FormatAuto  Format = "auto"
	FormatText  Format = "text"
	FormatBytes Format = "bytes"
)

// FileKind 是文件类型(读工具据此决定是否解码)。
type FileKind string

const (
	KindText   FileKind = "text"
	KindBinary FileKind = "binary"
	KindImage  FileKind = "image"
	KindDir    FileKind = "dir"
	// KindSymlink 只出现在 List 条目(下沉批C):条目本身是
	// 符号链接,目标类型未知——Stat 跟随链接给出目标 Kind
	// (指向根外被授权层拒绝),消费方据此区分「链接到目录」
	// 与普通文件,不必对每个条目 Stat。Stat/Read 结果不
	// 出现此值(恒为目标类型)。
	KindSymlink FileKind = "symlink"
	KindOther   FileKind = "other"
)

// Version 是内容哈希 + mtime + size 组成的版本凭证。
type Version string

// 默认上限(安全契约 §3.2)。
const (
	DefaultReadLimit  int64 = 1 << 20
	DefaultWriteLimit int64 = 4 << 20
	DefaultListLimit        = 2000
)

// VersionOf 计算版本凭证;provider 与测试共用同一算法。
func VersionOf(content []byte, modTime time.Time, size int64) Version {
	sum := sha256.Sum256(content)
	return Version(fmt.Sprintf("%s-%d-%d", hex.EncodeToString(sum[:8]), modTime.UnixNano(), size))
}

// FileInfo 是 stat 的结果。
type FileInfo struct {
	Path    Path
	Kind    FileKind
	Size    int64
	ModTime time.Time
	Version Version
}

// DirEntry 是列目录的一条。ModTime 与 Size 一起给调用方做缓存校验
// (如 context-inject 按清单签名判断文件是否变化、避免每轮重读)。
type DirEntry struct {
	Path    Path
	Name    string
	Kind    FileKind
	Size    int64
	ModTime time.Time
}

// ReadRequest 是有界读。
type ReadRequest struct {
	Path   Path
	Offset int64
	Limit  int64  // 0 = DefaultReadLimit
	Format Format // 空 = auto
}

// ReadResult 是读结果;二进制在 text 格式下返回 EBINARY。
type ReadResult struct {
	Content   string
	Truncated bool
	Version   Version
	Kind      FileKind
	MimeType  string
	Size      int64
}

// WriteRequest 是原子写。IfVersion 为空表示「新建或危险模式覆盖」。
type WriteRequest struct {
	Path       Path
	Content    []byte
	IfVersion  Version
	CreateDirs bool
}

// WriteResult 返回新版本凭证。
type WriteResult struct {
	Version Version
	Size    int64
}

// EditRequest 是精确替换;必须提供读到的 Version(read-before-edit)。
type EditRequest struct {
	Path      Path
	IfVersion Version
	Old, New  string
	All       bool
}

// EditResult 返回替换次数与新版本。Note 明示宿主做的换行归一
// (CRLF/LF 自动转换、字面转义还原、混合换行),空表示原样命中。
type EditResult struct {
	Replacements int
	Version      Version
	Note         string
}

// ListRequest 列目录。
type ListRequest struct {
	Path      Path
	Recursive bool
	MaxDepth  int
	Limit     int
}

// SearchRequest 搜索(可选能力)。
type SearchRequest struct {
	Path  Path
	Query string
	Limit int
}

// SearchResult 是搜索结果。
type SearchResult struct {
	Matches []SearchMatch
}

// SearchMatch 是一条命中。
type SearchMatch struct {
	Path Path
	Line int
	Text string
}

// FS 是文件系统契约。
type FS interface {
	Stat(ctx context.Context, p Path) (FileInfo, error)
	List(ctx context.Context, req ListRequest) ([]DirEntry, error)
	Read(ctx context.Context, req ReadRequest) (ReadResult, error)
	Write(ctx context.Context, req WriteRequest) (WriteResult, error)
	Edit(ctx context.Context, req EditRequest) (EditResult, error)
	Search(ctx context.Context, req SearchRequest) (SearchResult, error)
}

// Denied 构造一个「安全闸拒绝」错误:source 区分 cap / sandbox / approval。
func Denied(source, message string) error {
	return &seamerr.Error{Code: CodeDenied, Provider: "fs", Message: fmt.Sprintf("[source=%s] %s", source, message)}
}

// NotFound 构造 ENOENT。
func NotFound(p Path) error {
	return &seamerr.Error{Code: CodeNotFound, Provider: "fs", Message: fmt.Sprintf("路径不存在: %s", p)}
}

// Conflict 构造 ECONFLICT。
func Conflict(message string) error {
	return &seamerr.Error{Code: CodeConflict, Provider: "fs", Message: message}
}

// TooLarge 构造 ETOOLARGE。
func TooLarge(message string) error {
	return &seamerr.Error{Code: CodeTooLarge, Provider: "fs", Message: message}
}

// Invalid 构造 EINVALID。
func Invalid(message string) error {
	return &seamerr.Error{Code: CodeInvalid, Provider: "fs", Message: message}
}

// Chain 是 seam 插件提供的服务值:provider 安装底座,策略注册装饰器。
// 实现是 seam/chain 的泛型链,嵌入保留本包类型身份与方法签名。
type Chain struct {
	*chain.Chain[FS]
}

// NewChain 创建空链。
func NewChain() *Chain {
	return &Chain{Chain: chain.New[FS](chain.Options{
		NilBase:       func() error { return Invalid("fs: 底座实现不能为 nil") },
		DuplicateBase: func() error { return Invalid("fs: 已安装底座实现") },
		NilDecorator:  func() error { return Invalid("fs: 装饰器不能为 nil") },
		NoBase: func() error {
			return seamerr.New(seamerr.ErrUnimplemented, "fs", "没有安装 fs 实现", false)
		},
	})}
}

// Root 返回底座实现的宿主根目录。
//
// 它只供宿主适配层(node:fs 的根、诊断)使用,不进入 FS 接口:
// 装饰器仍然只负责一次调用的策略,不应该被要求理解「根」。
func (c *Chain) Root(ctx context.Context) (string, error) {
	base, ok := c.Base()
	if !ok {
		return "", seamerr.New(seamerr.ErrUnimplemented, "fs", "没有安装 fs 实现", false)
	}
	rooted, ok := base.(interface {
		Root(context.Context) (string, error)
	})
	if !ok {
		return "", seamerr.Unimplemented("fs", "fs 实现不暴露根目录")
	}
	return rooted.Root(ctx)
}

// pluginID 是 seam 插件的 id。
const pluginID = "seam-fs"

// EventObserve 是 fs 操作观察事件(观察,不是门禁;payload 见 docs/seam-fs.md)。
const EventObserve = "fs/observe"

// Plugin 返回 seam/fs 插件:只提供 fs 服务(Chain),不提供实现。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("fs", NewChain(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("fs")
}
