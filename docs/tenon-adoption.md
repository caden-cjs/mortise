# 榫尺接入与验证

[锁定清单](../tenon-spec.json)是本仓唯一的采用版本记录。榫尺维护跨项目约束，Mortise 维护项目边界、验证入口及以后的子系统合同。

## 研发入口

按照锁定提交中的 SKILL.md、docs/engineering.md、docs/consensus.md 和 docs/evidence.md 开展研发。项目规则与历史教训由本仓维护，见 [AGENTS.md](../AGENTS.md) 和 [LESSONS.md](../LESSONS.md)。不复制上游正文或校验器，也不将卯座的业务与架构规则反向写成通用规范。

## 本次文档改动如何验收

从 Mortise 根目录运行以下命令。第一条检查 JSON 格式，第二条确认锁定的提交能从指定仓库取得。第二条需要能访问 GitHub，不会修改任何远端。

```bash
python3 -m json.tool tenon-spec.json
spec_dir="$(mktemp -d)"
spec_repo="$(python3 -c 'import json; print(json.load(open("tenon-spec.json"))["repository"])')"
spec_commit="$(python3 -c 'import json; print(json.load(open("tenon-spec.json"))["commit"])')"
git -C "$spec_dir" init -q
git -C "$spec_dir" fetch --depth=1 "$spec_repo" "$spec_commit"
test "$(git -C "$spec_dir" rev-parse FETCH_HEAD)" = "$spec_commit"
```

同时核对本仓 Markdown 相对链接确实指向文件。上游的 `check-docs` 专查榫尺仓的入口结构，不在 Mortise 直接运行。上游的 `check-evidence` 尚未接入 Mortise 的可信 PR/CI 来源，本次不启用或声称通过合并门禁。

## 以后升级

通过一个小 PR 更新锁定提交，复核新规范影响和本仓验证入口。业务仓不用 fork，也不会随榫尺的 `main` 自动升级。
