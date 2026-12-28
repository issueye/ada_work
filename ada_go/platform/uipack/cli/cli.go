// Package cli 是 ada pack 命令的实现:前端插件 format 3 打包
// (bundle + ui.manifest.json + 可选签名 + 作者面 d.ts)。
//
// 与 install 家族同理独立成包:pack 只面对插件目录,不碰 kernel,
// 不让 host/cli 随打包逻辑变厚(AGENTS §5.3)。实现都在
// platform/uipack,这里只做参数解析与中文输出。
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/issueye/ada_go_v2/platform/cli"
	"github.com/issueye/ada_go_v2/platform/uipack"
)

var parserPack = cli.New(
	cli.Flag{Name: "-key", Aliases: []string{"--key"}, HasValue: true},
	cli.Flag{Name: "-key-id", Aliases: []string{"--key-id"}, HasValue: true},
	cli.Flag{Name: "-types", Aliases: []string{"--types"}},
)

// Runner 执行 pack 命令;Usage 由 host/cli 注入同一条总用法表。
type Runner struct {
	Usage func(io.Writer)
}

// New 创建一个 Runner。
func New(usage func(io.Writer)) Runner { return Runner{Usage: usage} }

// Pack 打包一个带 ui 段的插件目录。
func (r Runner) Pack(args []string, out, errOut io.Writer) int {
	return cli.Runner{Usage: r.Usage}.Run(args, out, errOut, 1, parserPack,
		func(p cli.Params, w, ew io.Writer) error {
			if len(p.Positional) == 0 || p.Positional[0] == "" {
				return cli.Usagef("需要给出插件目录")
			}
			dir := p.Positional[0]
			opts := uipack.Options{WriteTypes: p.Has("-types"), KeyID: p.String("-key-id")}
			if keyPath := p.String("-key"); keyPath != "" {
				data, err := os.ReadFile(keyPath)
				if err != nil {
					return fmt.Errorf("读取签名私钥失败: %w", err)
				}
				priv, err := uipack.ParsePrivateKey(data)
				if err != nil {
					return err
				}
				opts.SignKey = priv
			} else if opts.KeyID != "" {
				return cli.Usagef("-key-id 需要与 -key 私钥文件一起给")
			}
			res, err := uipack.Pack(dir, opts)
			if err != nil {
				return err
			}
			for _, warning := range res.Warnings {
				fmt.Fprintf(ew, "警告: %s\n", warning)
			}
			fmt.Fprintf(w, "已打包: %s@%s(format 3)\n", res.ID, res.Version)
			for _, c := range res.Components {
				fmt.Fprintf(w, "  组件 %s ← %s\n", c.Name, c.Module)
			}
			fmt.Fprintf(w, "bundle: %s(%d 字节)\nuiDigest: %s(已回写 plugin.json ui.digest)\n",
				res.BundlePath, res.BundleSize, res.Digest)
			if res.TypesPath != "" {
				fmt.Fprintf(w, "类型声明: %s\n", res.TypesPath)
			}
			if res.Signed {
				fmt.Fprintf(w, "已签名: plugin.sig.json(format 3,keyId=%s)\n组合摘要: %s\n", opts.KeyID, res.Payload)
			} else {
				fmt.Fprintln(w, "未签名: 发布时加 -key <私钥文件> -key-id <密钥名> 签名;未签名安装按 third-party 计")
			}
			return nil
		})
}
