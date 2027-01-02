// SPDX-License-Identifier: Apache-2.0
// Command registration extracted from the tsun900 fork.
package main

import (
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"github.com/qjfoidnh/BaiduPCS-Go/internal/pcscommand"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/converter"
	"github.com/urfave/cli"
)

func sharingCommands(app *cli.App) []cli.Command {
	return []cli.Command{
		{
			Name:      "transfer",
			Usage:     "转存文件/目录",
			UsageText: app.Name + " transfer <分享链接> <提取码>(如果有)",
			Category:  "百度网盘",
			Before:    reloadFn,
			Description: `
			转存文件/目录
	如果没有提取码或为整合式链接，则第二个位置留空；只能转存到当前网盘目录下，
	分享链接支持常规百度云链接, 支持长短秒传链接
` + "\t" + `
	实例：
	BaiduPCS-Go transfer pan.baidu.com/s/1VYzSl7465sdrQXe8GT5RdQ 704e
	BaiduPCS-Go transfer https://pan.baidu.com/s/1VYzSl7465sdrQXe8GT5RdQ 704e
	BaiduPCS-Go transfer https://pan.baidu.com/s/1VYzSl7465sdrQXe8GT5RdQ?pwd=704e

	`,
			Action: func(c *cli.Context) error {
				if c.NArg() < 1 || c.NArg() > 2 {
					cli.ShowCommandHelp(c, c.Command.Name)
					return nil
				}
				opt := &baidupcs.TransferOption{
					Download: c.Bool("download"),
					Collect:  c.Bool("collect"),
					Rname:    c.Bool("rname"),
					FsID:     c.String("fs_id"),
				}
				pcscommand.RunShareTransfer(c.Args(), opt)
				return nil
			},
			Flags: []cli.Flag{
				cli.BoolFlag{
					Name:  "download",
					Usage: "转存后直接下载到本地默认目录",
				},
				cli.BoolFlag{
					Name:  "collect",
					Usage: "多文件整合到一个文件夹中转存",
				},
				cli.BoolFlag{
					Name:  "rname",
					Usage: "秒传随机替换4位文件名提高成功率",
				},
				cli.StringFlag{
					Name:  "fs_id",
					Usage: "指定特定fs_id进行转存(用于绕过大文件夹数量限制)",
				},
			},
		},
		{
			Name:      "share",
			Usage:     "分享文件/目录",
			UsageText: app.Name + " share",
			Category:  "百度网盘",
			Before:    reloadFn,
			Action: func(c *cli.Context) error {
				cli.ShowCommandHelp(c, c.Command.Name)
				return nil
			},
			Subcommands: []cli.Command{
				{
					Name:        "set",
					Aliases:     []string{"s"},
					Usage:       "设置分享文件/目录",
					UsageText:   app.Name + " share set <文件/目录1> <文件/目录2> ...",
					Description: `支持任意有效天数, 支持自定义提取码.`,
					Action: func(c *cli.Context) error {
						if c.NArg() < 1 {
							cli.ShowCommandHelp(c, c.Command.Name)
							return nil
						}
						opt := &baidupcs.ShareOption{
							Password:   c.String("p"),
							Period:     c.Int("period"),
							IsCombined: c.Bool("f"),
						}
						pcscommand.RunShareSet(c.Args(), opt)
						return nil
					},
					Flags: []cli.Flag{
						cli.StringFlag{
							Name:  "p",
							Usage: "提取码",
							Value: "",
						},
						cli.IntFlag{
							Name:  "period",
							Usage: "有效天数, 0为永久",
							Value: 0,
						},
						cli.BoolFlag{
							Name:  "f",
							Usage: "输出带密码的完整链接格式",
						},
					},
				},
				{
					Name:      "list",
					Aliases:   []string{"l"},
					Usage:     "列出已分享文件/目录",
					UsageText: app.Name + " share list",
					Action: func(c *cli.Context) error {
						pcscommand.RunShareList(c.Int("page"))
						return nil
					},
					Flags: []cli.Flag{
						cli.IntFlag{
							Name:  "page",
							Usage: "分享列表的页数",
							Value: 1,
						},
					},
				},
				{
					Name:        "cancel",
					Aliases:     []string{"c"},
					Usage:       "取消分享文件/目录",
					UsageText:   app.Name + " share cancel <shareid_1> <shareid_2> ...",
					Description: `目前只支持通过分享id (shareid) 来取消分享.`,
					Action: func(c *cli.Context) error {
						if c.NArg() < 1 {
							cli.ShowCommandHelp(c, c.Command.Name)
							return nil
						}
						pcscommand.RunShareCancel(converter.SliceStringToInt64(c.Args()))
						return nil
					},
				},
			},
		},
		{
			Name:      "export",
			Aliases:   []string{"ep"},
			Usage:     "导出文件/目录",
			UsageText: app.Name + " export <文件/目录1> <文件/目录2> ...",
			Description: `
	导出网盘内的文件或目录, 原理为秒传文件, 此操作会生成导出文件或目录的命令.

	注意!!! :
	由于秒传已经失效, 导出信息已无法用做公开分享
	无法导出 20GB 以上的文件!!
	无法导出文件的版本历史等数据!!
	并不是所有的文件都能导出成功, 程序会列出无法导出的文件列表.

	示例:

	导出当前工作目录:
	BaiduPCS-Go export

	导出所有文件和目录, 并设置新的根目录为 /root` + " " + `
	BaiduPCS-Go export -root=/root /

	导出 /我的资源
	BaiduPCS-Go export /我的资源
`,
			Category: "百度网盘",
			Before:   reloadFn,
			Action: func(c *cli.Context) error {
				pcspaths := c.Args()
				if len(pcspaths) == 0 {
					pcspaths = []string{"."}
				}

				pcscommand.RunExport(pcspaths, &pcscommand.ExportOptions{
					RootPath:   c.String("root"),
					SavePath:   c.String("out"),
					MaxRetry:   c.Int("retry"),
					Recursive:  c.Bool("r"),
					LinkFormat: c.Bool("link"),
					StdOut:     c.Bool("stdout"),
				})
				return nil
			},
			Flags: []cli.Flag{
				cli.StringFlag{
					Name:  "root",
					Usage: "设置要导出文件或目录的根路径, 可以是相对路径",
				},
				cli.StringFlag{
					Name:  "out",
					Usage: "导出文件信息的保存路径",
				},
				cli.IntFlag{
					Name:  "retry",
					Usage: "导出失败的重试次数",
					Value: 3,
				},
				cli.BoolFlag{
					Name:  "r",
					Usage: "递归导出",
				},
				cli.BoolFlag{
					Name:  "link",
					Usage: "以通用秒传链接格式导出(将丢失路径信息)",
				},
				cli.BoolFlag{
					Name:  "stdout",
					Usage: "导出信息不存文件, 直接打印至标准输出",
				},
			},
		},
	}
}
