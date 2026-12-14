// OnSuccessCmd 下载后本地命令执行（R-20261207-004 ③）。
//
// 安全部署三道闸：
//  1. exec.CommandContext 直接参数化执行，绝不经过 shell（无 cmd/bash 中间层）；
//  2. 命令串禁用字符黑名单：管道 | / 分号 ; / 反引号 `（契约点名）外加 shell
//     链接符 & 与换行符一律拒绝——exec.Command 本身不经 shell，此校验是纵深防御，
//     防止配置被改写后借 shell 元字符拼接第二条命令（注：实现面是黑名单而非
//     白名单，`<` `>` `%` `^` 等不属于被拒集合，会原样传给被调程序）；
//  3. 工作目录固定为下载文件所在目录（下载目录），命令拿不到进程 cwd 权限面。
//
// 占位符 {{path}}/{{size}} 在分词之后逐 token 替换：含空格的文件路径不会被
// 拆成多个参数（配置里无需给 {{path}} 加引号）。
package webhook

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// cmdTimeout 下载后命令单次执行上限（防脚本挂死泄漏 goroutine）。
const cmdTimeout = 60 * time.Second

// forbiddenChars 命令串注入字符黑名单（白名单校验的实现面）。
const forbiddenChars = "|;&`\n\r"

// RunOnSuccessCmd 任务成功终态的本地命令钩子；OnSuccessCmd 为空 = 零行为。
func (n *Notifier) RunOnSuccessCmd(path string, size int64) error {
	raw := strings.TrimSpace(n.cfg.OnSuccessCmd)
	if raw == "" {
		return nil
	}
	argv, err := BuildArgs(raw, path, size)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = filepath.Dir(path) // 工作目录限下载目录
	return cmd.Run()
}

// RunOnErrorCmd 任务失败终态的本地命令钩子（R-20261207-008 ④）：与
// OnSuccessCmd 同款黑名单校验 + 占位符替换 + exec.CommandContext 参数化执行
// （不经 shell）。占位符 {{path}}/{{size}} 语义同 success 路径，另支持
// {{error}}（失败原因，可含空格——分词后逐 token 替换，单参数不拆分）。
//
// 与 success 路径的两点差异（终审遗留收敛的口径说明）：
//  1. {{path}} 取输出文件名（TaskEvent.Name 同口径）而非完整路径——失败终态
//     产物可能不存在/不完整，事件 wire 载荷本就只含 name 字段；
//  2. cmd.Dir 不绑定下载目录（钩子入参拿不到任务目录），继承进程工作目录。
func (n *Notifier) RunOnErrorCmd(name string, size int64, errMsg string) error {
	raw := strings.TrimSpace(n.cfg.OnErrorCmd)
	if raw == "" {
		return nil
	}
	argv, err := BuildArgs(raw, name, size)
	if err != nil {
		return err
	}
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{{error}}", errMsg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	return cmd.Run()
}

// BuildArgs 解析命令串为 argv（空白分词 + 双引号分组），并逐 token 替换
// {{path}}/{{size}} 占位符。含禁用字符或未闭合引号即报错，绝不执行。
func BuildArgs(line, path string, size int64) ([]string, error) {
	for _, r := range line {
		if strings.ContainsRune(forbiddenChars, r) {
			return nil, fmt.Errorf("webhook: command contains forbidden character %q", r)
		}
	}
	argv, err := tokenize(line)
	if err != nil {
		return nil, err
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("webhook: empty command")
	}
	sizeStr := strconv.FormatInt(size, 10)
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{{path}}", path)
		argv[i] = strings.ReplaceAll(argv[i], "{{size}}", sizeStr)
	}
	return argv, nil
}

// tokenize 空白分词，双引号分组（字面取值，无任何 shell 插值/转义展开）。
func tokenize(line string) ([]string, error) {
	var argv []string
	var cur strings.Builder
	inQuote, hasTok := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '"':
			inQuote = !inQuote
			hasTok = true
		case (c == ' ' || c == '\t') && !inQuote:
			if hasTok {
				argv = append(argv, cur.String())
				cur.Reset()
				hasTok = false
			}
		default:
			cur.WriteByte(c) // UTF-8 多字节序列逐字节透传，无损
			hasTok = true
		}
	}
	if inQuote {
		return nil, fmt.Errorf("webhook: unterminated quote in command")
	}
	if hasTok {
		argv = append(argv, cur.String())
	}
	return argv, nil
}
