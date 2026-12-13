package importer

import (
	"context"
	"encoding/json"
	"fmt"

	"mini-scada/internal/mgp"
	"mini-scada/internal/mgp/status"
	"mini-scada/internal/mgp/worker"
)

// mgpEngine 返回当前 MGP 转换引擎：go（默认，纯 Go 模块）或 docker（Python 参考实现回退）。
// 校验逻辑集中在 internal/mgp/status，供导入链路与系统诊断共用。
func mgpEngine() (string, error) { return status.EngineFromEnv() }

// mgpIsolation 返回 Go 引擎的执行方式：worker（默认，受限子进程）或 inproc（测试/兼容）。
func mgpIsolation() (string, error) { return status.IsolationFromEnv() }

// runMGPWithGo 用纯 Go 模块转换 MGP，并复用 validateMGPFiles 的清单/摘要/结构校验。
// 转换失败必须返回错误，不允许回退到 Docker 或静默降级。默认在受限子进程中执行。
// tmpBase 是转换临时目录的根（数据目录内），避免依赖系统临时目录权限。
func runMGPWithGo(ctx context.Context, data []byte, mode, tmpBase string) (mgpOutput, error) {
	var out mgpOutput
	if err := ctx.Err(); err != nil {
		return out, err
	}
	isolation, err := mgpIsolation()
	if err != nil {
		return out, err
	}
	var result *mgp.Result
	if isolation == "worker" {
		result, err = worker.Run(ctx, data, mode, tmpBase)
	} else {
		result, err = mgp.ConvertContext(ctx, data, mode)
	}
	if err != nil {
		return out, err
	}
	manifestBytes, err := json.Marshal(result.Manifest)
	if err != nil {
		return out, fmt.Errorf("序列化转换清单: %w", err)
	}
	files := map[string][]byte{
		"editable.ht.json": result.EditableHT,
		"preview.png":      result.PreviewPNG,
		"candidates.json":  result.CandidatesJSON,
		"diagnostics.json": result.DiagnosticsJSON,
	}
	if mode == "appearance" || mode == "hybrid" {
		files["appearance.ht.json"] = result.AppearanceHT
	}
	return validateMGPFiles(manifestBytes, files, data, mode)
}
