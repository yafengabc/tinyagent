package tools

import "context"

func registerPlan(add func(*Tool)) {
	add(&Tool{
		Name: "plan",
		Desc: "为长任务建立或更新计划：goal、acceptance、todos。需要拆小剩余工作时可再次调用；已完成的 TODO 会保留。",
		Params: obj(map[string]any{
			"goal":       prop("string", "任务目标"),
			"acceptance": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "验收命令或标准"},
			"todos": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":  prop("string", "步骤描述"),
						"verify": prop("string", "可选的 shell 验证命令，例如 go test ./..."),
					},
					"required": []string{"title"},
				},
				"description": "按顺序执行的小步骤",
			},
		}, "goal", "todos"),
		Run: func(ctx context.Context, args map[string]any, env *Env) (string, error) {
			return "plan recorded", nil
		},
	})
	add(&Tool{
		Name: "todo_done",
		Desc: "标记一个 TODO 完成；id 为 plan 返回的编号（T1、T2…），result 写验证结果。",
		Params: obj(map[string]any{
			"id":     prop("string", "TODO 编号，例如 T1"),
			"result": prop("string", "完成情况/验证结果"),
		}, "id"),
		Run: func(ctx context.Context, args map[string]any, env *Env) (string, error) {
			return "todo updated", nil
		},
	})
}
