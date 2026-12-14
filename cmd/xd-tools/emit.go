// emit.go —— R-20261207-006：xd-tools 全子命令 --format 机器输出契约。
//
// 统一输出器 emitResult：
//   - text（默认）：零行为差异——成功输出由各子命令自行打印（保持既有格式），
//     失败信息走 stderr、exit 1；
//   - json：stdout 仅输出一行机器契约 JSON，日志/进度一律 stderr（⑥）：
//     成功 {"status":"completed", ...业务字段}
//     失败 {"status":"failed","error":"..."} 且 exit code 非 0
//     业务字段名与既有 text 输出键语义一致（稳定英文键）。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// 输出格式取值。
const (
	formatText = "text"
	formatJSON = "json"
)

// normalizeFormat 校验 --format 取值；非法值报错（由调用方 die）。
func normalizeFormat(s string) (string, error) {
	switch s {
	case "", formatText:
		return formatText, nil
	case formatJSON:
		return formatJSON, nil
	default:
		return "", fmt.Errorf("--format 仅支持 text|json，得到 %q", s)
	}
}

// completedJSON 组装成功响应：{"status":"completed", ...fields}。
// fields 为业务字段（不得含 status 键；含则忽略调用方的同名键）。
// 手工拼装保证 status 恒为首个键（人类可读性），键序其余按 map 字典序。
func completedJSON(fields map[string]any) ([]byte, error) {
	if len(fields) == 0 {
		return []byte(`{"status":"completed"}`), nil
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimPrefix(b, []byte("{"))
	if len(trimmed) == 0 {
		return []byte(`{"status":"completed"}`), nil
	}
	out := make([]byte, 0, len(`{"status":"completed",`)+len(trimmed)+1)
	out = append(out, `{"status":"completed",`...)
	out = append(out, trimmed...)
	return append(out, '\n'), nil
}

// failedJSON 组装失败响应：{"status":"failed","error":msg}。
func failedJSON(msg string) []byte {
	b, err := json.Marshal(map[string]any{"status": "failed", "error": msg})
	if err != nil { // msg 理论上不可失败；兜底防崩溃
		return []byte(`{"status":"failed","error":"internal marshal error"}` + "\n")
	}
	return append(b, '\n')
}

// ensureLine 保证结尾恰一个换行。
func ensureLine(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\n' {
		return b
	}
	return append(append([]byte{}, b...), '\n')
}

// emitResult 统一出口：返回进程退出码（成功 0 / 失败 1）。
//   - err != nil：json → stdout {"status":"failed","error":...}；text → stderr 原样错误。
//   - err == nil：json → stdout {"status":"completed",...}；text → 不输出（子命令已自行打印）。
//
// stdout/stderr 抽象为 io.Writer 供单测注入（emit_test.go 断言三种形状）。
func emitResult(stdout, stderr io.Writer, fields map[string]any, err error, format string) int {
	if err != nil {
		if format == formatJSON {
			_, _ = stdout.Write(ensureLine(failedJSON(err.Error())))
		} else {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}
	if format != formatJSON {
		return 0
	}
	b, merr := completedJSON(fields)
	if merr != nil {
		_, _ = stdout.Write(ensureLine(failedJSON("result marshal error: " + merr.Error())))
		return 1
	}
	_, _ = stdout.Write(b)
	return 0
}
