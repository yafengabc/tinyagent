package tools

import (
	"context"
	"fmt"
)

func registerNote(add func(*Tool)) {
	add(&Tool{
		Name: "note",
		Desc: "写入项目或全局记忆。scope=project 写 .agent/context.md，scope=global 写 TA_HOME/memory.md。",
		Params: obj(map[string]any{
			"scope":   prop("string", "project 或 global"),
			"section": prop("string", "章节，例如 State / Decisions / TODO"),
			"content": prop("string", "要记住的内容"),
			"mode":    prop("string", "append（默认）或 replace"),
		}, "scope", "content"),
		Run: runNote,
	})
}

func runNote(ctx context.Context, args map[string]any, env *Env) (string, error) {
	scope := toStr(args["scope"])
	content := toStr(args["content"])
	if content == "" {
		return "", fmt.Errorf("ERR: content is empty")
	}
	mode := toStr(args["mode"])
	path, err := env.Memory.Note(scope, toStr(args["section"]), content, mode == "replace")
	if err != nil {
		return "", err
	}
	return "ok: updated " + path, nil
}

func registerDone(add func(*Tool)) {
	add(&Tool{
		Name: "done",
		Desc: "任务完成时调用，answer 为给用户的最终说明。",
		Params: obj(map[string]any{
			"answer": prop("string", "最终说明"),
		}, "answer"),
		Run: func(ctx context.Context, args map[string]any, env *Env) (string, error) {
			return toStr(args["answer"]), nil
		},
	})
}
