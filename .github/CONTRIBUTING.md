# 贡献指南

感谢你关注并参与 **PDMix**！无论是反馈 Bug、补充数据库方言与交换格式兼容，还是提交代码改进，都非常欢迎。

## 开发环境

- macOS 14 或更高版本
- Go 1.24 或更高版本
- Xcode 或 Command Line Tools（用于编译 AppKit 前端与 CGO 静态库）
- 如涉及 JDBC 或 Java 源码导入功能，需本机安装 JDK 17+

## 本地构建与检查

```bash
# 静态检查与单元测试
go vet ./...
go test ./...

# 构建 macOS 应用与命令行工具
./tools/build.sh

# 启动应用或运行 CLI
open dist/PDMix.app
./dist/pdmixctl --help
```

## 提交建议

1. **聚焦单一主题**：每个 PR 尽量只解决一个问题或完成一项独立功能，便于审查。
2. **保持零外部 Go 依赖（如非必要）**：引擎核心尽量使用 Go 标准库实现；如需引入新依赖，请先通过 Issue 讨论。
3. **脱敏样例数据**：Issue 或 PR 中附带的 `.pdm`、`.sql`、截图等请确保不包含真实业务敏感信息。
4. **代码风格**：Go 代码请使用 `gofmt` 格式化，Objective-C 代码与现有 `macos/` 目录风格保持一致。

## 贡献许可条款

根据 [LICENSE](../LICENSE) 第 3 条，除非另有书面约定，你向本仓库提交的 Pull Request、补丁或其他贡献，即表示你同意版权持有人同时在本项目的 **GNU AGPL v3.0（含 Section 2 排除条款）** 与 **商业授权** 双协议下许可和分发该贡献。
