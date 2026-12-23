<div align="center">
  <img src="docs/images/pdmix-icon.png" width="112" height="112" alt="PDMix 应用图标">
  <h1>PDMix</h1>
  <p><strong>原生 macOS 数据库建模工具</strong></p>
  <p>把模型 XML、SQL 脚本或 SQLite 数据库读成一份可编辑模型，在画布上改结构，再导出 DDL、交换文件与报告。</p>
  <p><code>macOS 14+</code> · <code>Go 1.24</code> · <code>AppKit</code> · 无 WebView</p>
  <p><strong>简体中文</strong> · <a href="docs/README-en.md">English</a></p>
  <p>
    <img src="https://img.shields.io/badge/version-1.0-4F46E5" alt="版本 1.0">
    <img src="https://img.shields.io/badge/platform-macOS%2014%2B-000000" alt="支持 macOS 14 及以上">
    <img src="https://img.shields.io/badge/Go%20%2B%20AppKit-%E5%8D%95%E8%BF%9B%E7%A8%8B%E5%8E%9F%E7%94%9F-00ADD8?logo=go&logoColor=white" alt="使用 Go 与 AppKit 原生开发">
    <img src="https://img.shields.io/badge/%E6%A8%A1%E5%9E%8B%E7%B1%BB%E5%9E%8B-12-0EA5E9" alt="12 种模型类型">
    <img src="https://img.shields.io/badge/SQL%20%E6%96%B9%E8%A8%80-8-16A34A" alt="8 种 SQL 方言">
  </p>
  <p>
    <a href="#可以做什么">可以做什么</a> ·
    <a href="#功能全景">功能全景</a> ·
    <a href="#模型主线">模型主线</a> ·
    <a href="#架构">架构</a> ·
    <a href="#数据库方言与实测边界">实测边界</a> ·
    <a href="#下载与安装">安装与构建</a> ·
    <a href="#命令行">命令行</a>
  </p>
</div>

![PDMix 物理数据模型主界面：表卡片画布、对象浏览器与属性检查器](docs/images/macos-pdm.png)

| 一张原生画布 | 一条双向通道 | 一套可交付的格式 |
| --- | --- | --- |
| 表卡片固定 254 pt 宽、默认露出 7 个字段，字段、键、索引与关系连线全部由 AppKit 自绘；缩放、自动布局、导出图与窗口分辨率无关。 | 三个起点——模型 XML、SQL DDL 脚本、SQLite 数据库——都读成同一份可编辑模型，改完可以原路写回，也可以换一条路出去。 | 工作副本存成 `.schema`（JSON），交换走文本格式：DDL、模型 XML、BPMN、BPEL、XMI、XSD、DOCX、PNG/PDF/SVG。人可读，Git 可 diff。 |

> **设计取舍**
>
> 目标很窄：让模型文件在 macOS 上能被正常打开、编辑、比较和交付。界面用 AppKit 自绘，不引入 WebView；引擎用 Go 写，编成静态库直接链进应用——一个进程、一个可执行文件，不监听端口，也没有第二个运行时。
>
> 模型存成 JSON 工作副本，交换一律走文本格式：能被人读、能被 Git 比对、能被脚本批量处理。

---

## 可以做什么

四类日常工作，每一类都能在菜单里找到入口。

| 要做的事 | 怎么做 |
| --- | --- |
| **接手一份已有模型** | 打开 `.pdm`、`.cdm`、`.ldm`、`.erx`、`.bpmn`、`.xmi` 等模型文件，直接进入画布编辑；改完另存为 `.schema` 工作副本，也可以按原格式写回。 |
| **把脚本或数据库变成模型** | 打开 `.sql`、`.txt`（可指定源方言）或 `.sqlite` 数据库，逆向出表、字段、键、索引与注释，再补类型、加关系、画图。 |
| **把模型交付出去** | 生成 8 种方言的 DDL、SQLite 变更脚本、BPMN/BPEL/XMI/XSD 等交换文件，或导出模型报告与 PNG/JPEG/PDF/SVG 图。 |
| **批量与自动化** | 应用内用 VBScript 子集批量改属性；终端里用 `pdmixctl` 跑同一套引擎，便于写进脚本或流水线。 |

模型文件、SQL 脚本、数据库三者在 PDMix 里是同一份模型的不同写法：进来时归一成可编辑模型，出去时再决定落到哪种格式。

## 功能全景

| 领域 | 内置能力 |
| --- | --- |
| **模型体系** | 12 种模型：物理 PDM、概念 CDM、逻辑 LDM、业务流程 BPM、企业架构 EAM、面向对象 OOM、XML XSM、数据移动 DMM、需求 RQM、自由 FEM、项目 PRJ、影响分析 IAM。支持 CDM/LDM 继承绘制与 PDM 生成、PDM 表映射、同类型模型比较与逐项合并。 |
| **画布建模** | 固定宽度表卡片的自绘画布、多张物理图切换、自动布局、关系连线走线与符号显隐；左侧对象浏览器支持搜索定位，右侧检查器实时编辑属性，表编辑器管理字段名称、代码、类型、默认值、可空与备注。 |
| **物理设计** | 水平拆分、垂直拆分、合并关联表、冗余字段；行分区、表快捷方式与副本、域与序列、主键/唯一键/列索引、包与物理图。 |
| **数据库工程** | 8 种方言生成 DDL；SQLite 变更脚本生成与应用、数据浏览、列统计、测试数据生成、容量估算；JDBC 连接逆向、Cube 数据导出为 CSV 或 TXT。 |
| **多维模型** | 从 PDM 生成事实、度量、维度层级与 Cube，维护 Cube 维度关联，从 PDM 映射转换为 ETL。 |
| **交换与迁移** | 模型 XML 双向（`.pdm`、`.cdm`、`.ldm` 等）、ERwin 单个导入与批量迁移、BPMN 2.0、WS-BPEL 2.0、UML XMI、Rational Rose、SIMUL8 XS8、XSD/DTD/XDR、Visio VDX/VSDX、Excel 表与字段、Word 需求、Java 源码与 Eclipse 项目、Azure DevOps 工作项。 |
| **分析与报告** | 依赖矩阵、影响与血缘追踪、管理追踪链接、模型报告与列表报告（`.sreport` 模板）、依赖规则表；图可导出 PNG、JPEG、PDF、SVG 或直接打印。 |
| **脚本与协作** | VBScript 子集批量改属性（单次运行上限 500 万步）；本地仓库或自建 HTTP 仓库服务，提供版本、分支、变更单审批（提交 / 通过 / 退回 / 拒绝）、共享术语表与模型库门户。 |

## 模型主线

模型之间不是并列的 12 个孤岛，而是一条可以往返的链路。同一份 `.schema` 在工作副本里始终可编辑，出去时再决定落到哪种格式。

| 起点 | 中间产物 | 出口 |
| --- | --- | --- |
| CDM / LDM（实体、属性、继承） | 生成 PDM（保留来源与生成记录） | DDL、模型 XML |
| PDM（表、字段、键、索引、视图、域、序列、包） | 生成 DMM 或 Cube（事实、度量、维度） | `.sql`、`.dmm`、Cube 数据 |
| 现有 `.sql` / `.sqlite` / JDBC 连接 | 逆向为 PDM | 继续建模，或与另一版本比较 |
| `.pdm` `.cdm` `.ldm` `.erx` `.bpmn` 等交换文件 | 解析为对应模型类型 | 再导出到任意其他格式 |

打开文件时按扩展名路由，不需要先声明格式：

| 输入 | 识别与处理 |
| --- | --- |
| `.schema` | JSON 工作副本（UTI `com.pdmix.model`），含生成记录与表副本绑定 |
| `.pdm` `.cdm` `.ldm` `.bpm` `.eam` `.oom` `.xsm` `.dmm` `.rqm` `.fem` `.prj` | 模型 XML，按模型类型读取图形与对象 |
| `.sql` `.txt` | 解析 DDL；可选源方言，达梦脚本可凭 `NOT CLUSTER PRIMARY KEY`、`STORAGE(ON …)` 等特征自动识别 |
| `.sqlite` `.sqlite3` `.db` | 读 `sqlite_master` 逆向为 PDM，保留索引与列定义 |
| `.erx` / `.bpmn` `.bpmn2` / `.bpel` `.wsbpel` / `.xmi` `.uml` / `.mdl` / `.xs8` / `.xsd` `.dtd` `.xdr` / `.vsdx` `.vdx` / `.docx` | 按扩展名进入 ERwin、BPMN、BPEL、UML、Rose、SIMUL8、XML 定义、Visio、Word 需求各自的解析器 |

### 跨工具互通示例

在 macOS 上通过 PDMix 编辑并导出 `.pdm` 后，可直接在 **PowerDesigner 16.5** 中打开，表结构、主键/外键、字段类型与关系连线均可正常还原：

![从 macOS 端 PDMix 导出 .pdm 后在 PowerDesigner 16.5 中打开的效果](docs/images/powerdesigner-16.5-pdm.jpg)

---

## 架构

界面与引擎是两套语言，但只有一份产物。

```text
PDMix/
├── cmd/
│   ├── bridge/        # C 桥：JSON 请求进、JSON 结果出（buildmode=c-archive → libengine.a）
│   └── pdmixctl/     # 命令行入口，复用同一批 internal 包
├── internal/          # 20 个领域包
│   ├── schema/        # 可编辑物理模型、比较合并、生成、影响分析（9.5k 行）
│   ├── sqlmodel/      # DDL 生成与解析、SQLite、迁移、方言差异（4.2k 行）
│   ├── pdm/           # 模型 XML 读写与表映射
│   ├── dmm/ uml/ xmlmodel/ bpmn/ bpel/ erwin/ visio/ simul8/   # 各家交换格式
│   ├── javamodel/ wordrqm/ workbook/ workitems/               # Java、Word、Excel、Azure DevOps
│   └── report/ repository/ jdbc/ vbscript/ modelio/           # 报告、仓库、JDBC、脚本、格式分发
├── macos/             # AppKit 界面：画布、编辑器、工作区、文档（6 个 .m + 4 个头文件）
├── resources/macos/   # Info.plist、图标与文档类型声明
├── tools/
│   ├── build.sh       # 编译引擎、链接、lipo 合并、ad-hoc 签名
│   └── package-dmg.sh # 打包可分发的 DMG 安装镜像（支持签名与公证）
└── docs/              # 英文文档、AGPL 协议原文、展示官网（index.html）与图片
```

构建脚本先把 `cmd/bridge` 编成静态库 `libengine.a`，再用 `clang` 把 `macos/*.m` 与它链成同一个可执行文件。界面调引擎只走一层 C 接口 `SSRun`：传一个 JSON 字典，拿回一个 JSON 字典。于是没有本地 HTTP 服务，没有进程间通信，也没有前后端两份数据模型需要同步。

| 层 | 文件 | 代码规模 | 职责 |
| --- | --- | ---: | --- |
| Go 引擎 | 105 | ~35k 行 | 模型、转换、SQL、报告、仓库 |
| AppKit 前端 | 10 | ~10.5k 行 | 画布绘制、编辑器、工作区、文档与菜单 |
| 构建与打包脚本 | 2 | ~130 行 | 编译、链接、lipo、签名与 DMG 打包 |

只有两条路径会调用外部 `java`：JDBC 连接，以及 Java 源码导入。两者都内嵌了 `.java` 源文件，用 `java --source 17` 的单文件模式直接运行，不需要预先编译或安装额外组件。

## 数据库方言与实测边界

八个方言共用一套模型，方言差异收在生成与解析两端：标识符大小写、自增写法、约束语法、`DEFAULT` 与 `ON DELETE` 的可选值。

| 方言 | DDL 生成 | SQL 脚本逆向 | 状态 |
| --- | :---: | :---: | --- |
| SQLite | ✓ | ✓ | 已实测：读库、变更脚本、数据浏览、列统计 |
| MySQL | ✓ | ✓ | 已实测：5.7.24 建表脚本 |
| 达梦 DM8 | ✓ | ✓ | 建表、键、视图、物化视图、序列、注释与 `ALTER TABLE` 覆盖完整 |
| PostgreSQL | ✓ | ✓ | 语句生成与文本解析，未逐项连库验证 |
| Oracle | ✓ | ✓ | 语句生成与文本解析，未逐项连库验证 |
| SQL Server | ✓ | ✓ | 语句生成与文本解析，未逐项连库验证 |
| SAP HANA | ✓ | ✓ | 原厂 1.0 XDB 定义可载入，`%R%` 建表变量待支持 |
| ANSI SQL | ✓ | ✓ | 作为通用落地格式 |

## 键盘操作

| 快捷键 | 功能 | 快捷键 | 功能 |
| --- | --- | --- | --- |
| ⌘N | 新建物理数据模型 | ⌘F | 搜索模型对象 |
| ⌘O | 打开模型、SQLite 数据库或 SQL 脚本 | ⌘T / ⌘L | 新建表 / 新建外键 |
| ⌘S | 保存为 `.schema` | ⌘E | 生成 SQL |
| ⌘Z / ⇧⌘Z | 撤销 / 重做 | ⌘P | 打印当前图 |
| ⌘= / ⌘- / ⌘0 | 放大 / 缩小 / 适合窗口 | ⌘W | 关闭窗口 |

其余入口在菜单里：文件、编辑、模型、数据库、分析、工具、仓库、显示。

---

## 下载与安装

需要 **macOS 14（Sonoma）或更高版本**（macOS 26+ 启用 Liquid Glass 外观，macOS 14–15 自动回退为系统毛玻璃效果）。

1. 前往 GitHub **Releases** 页面下载最新的 `PDMix-*.dmg`。
2. 打开镜像，将 `PDMix.app` 拖入「应用程序（Applications）」目录。

> 如果下载的是未公证（ad-hoc 签名）的构建包，首次打开时 macOS Gatekeeper 可能会拦截提示「无法验证开发者」或「已损坏」。可在终端执行以下命令清除隔离属性后再打开：

```bash
sudo xattr -cr /Applications/PDMix.app
```

## 从源码构建

构建需要 macOS 14 或更高版本、Go 1.24 或更高版本，以及 Xcode 或 Command Line Tools（使用 macOS 26+ SDK 构建时自动启用 Liquid Glass 支持）。

```bash
git clone https://github.com/vscoder-loong/PDMix.git
cd PDMix
./tools/build.sh
open dist/PDMix.app
```

脚本产出 `dist/PDMix.app` 与命令行工具 `dist/pdmixctl`，使用 ad-hoc 签名，可直接双击运行。默认只构建当前机器架构；需要同时包含 arm64 与 x86_64（通用二进制）时：

```bash
./tools/build.sh --universal
```

如需打包成 `.dmg` 安装镜像：

```bash
./tools/package-dmg.sh
```

若具备 Apple Developer ID，可通过环境变量启用正式签名与公证（`SIGN_IDENTITY`、`NOTARY_PROFILE`），详见 [tools/package-dmg.sh](tools/package-dmg.sh)。

## 命令行

`pdmixctl` 与图形界面共用同一批 `internal` 包，适合批量转换、出 DDL、跑仓库服务。

| 命令 | 用途 |
| --- | --- |
| `demo` | 输出示例模型 |
| `inspect FILE [DIALECT]` | 读取模型并输出 JSON，可指定 SQL 源方言 |
| `ddl FILE [DIALECT]` | 生成数据库 DDL |
| `pdm FILE` | 导出模型 XML |
| `generate FILE KIND [DIALECT]` | 逐级生成模型，`KIND` 为 `cdm`、`ldm`、`pdm` 或 `dmm` |
| `compare CURRENT SOURCE` | 比较两份模型 |
| `migration BEFORE AFTER` | 生成 SQLite 迁移脚本 |
| `dmm-sql` / `dmm-reverse` / `dmm-validate` | 复制模型生成、逆向与校验 |
| `xml FILE` | 读写 XML 定义，可选 `xsd`、`dtd`、`xdr` |
| `bpmn` / `bpel` / `xmi` / `xs8` / `word` / `rules` | 交换格式与规则表 |
| `erwin FILE` / `erwin-batch` | ERwin 导入与批量迁移，可限定 `cdm`、`ldm`、`pdm` 或 `all` |
| `eclipse MODEL NEW_DIR` / `java` / `java-sync` | Eclipse 项目与 Java 源码 |
| `repository --help` / `ado --help` | 仓库服务与 Azure DevOps 工作项 |

从示例模型走一遍完整链路：

```bash
./dist/pdmixctl demo > example.schema
./dist/pdmixctl inspect example.schema
./dist/pdmixctl ddl example.schema sqlite > example.sql
./dist/pdmixctl pdm example.schema > example.pdm
./dist/pdmixctl --help
```

## 已知边界

- **模型 XML 只支持文本形式。** 原生二进制模型文件需先在原工具里另存为 XML，才能读入；从 PDMix 导出的 `.pdm` 已实测可在 PowerDesigner 16.5 中正常打开，更多模型类型与工具的双向回读仍在持续验证中。
- **跨版本与跨架构未完全实测。** 应用构建目标为 `macOS 14.0+` 通用二进制，已通过编译、架构、签名与 Rosetta 启动检查，但目前只在 Apple Silicon 的 macOS 27.3 上实际运行过，**macOS 14/15 与 Intel 实机待验**。
- **仓库是自建的。** 本地仓库或自建 HTTP 服务，没有云端托管与账号体系。
- **JDBC 与 Java 导入依赖本机 JDK 17+**，以及对应数据库的驱动 JAR。

## 许可协议

本项目采用 **GNU AGPL v3.0 + 商业授权（双协议）**，并附加 **No-Claude（排除 Anthropic, PBC）条款**，完整文本见 [LICENSE](LICENSE) 与 [docs/LICENSE-AGPL-3.0.txt](docs/LICENSE-AGPL-3.0.txt)：

- **非排除主体（个人/开发者/社区）**：遵循 GNU AGPL v3.0 免费使用与修改；若对外分发衍生作品或通过网络向用户提供修改后的服务，须完整开源对应源码。
- **商业闭源授权**：如需在不遵守 AGPL v3.0 开源义务的前提下用于闭源或商业产品，请联系作者（`Loongking@linux.do`）获取书面商业授权。
- **No-Claude 排除条款**：明确不向 **Anthropic, PBC** 及其关联实体、代表其行事的人员与自动化系统/爬虫/训练与评测流水线（含 Claude、ClaudeBot 等）授予任何使用、抓取、训练、微调、蒸馏或评测许可。

## 反馈与贡献

欢迎通过 Issue 反馈 Bug、文件兼容问题或功能建议，也欢迎提交 PR。尤其欢迎以下方向的实测反馈与贡献：

- Intel Mac 实机运行验证
- PostgreSQL、Oracle、SQL Server、SAP HANA 等方言的实库 DDL 与逆向验证
- 各类模型交换文件（`.pdm`、`.erx`、`.bpmn`、`.xmi` 等）的解析边界案例

## 特别鸣谢

- [LINUX DO 社区（linux.do）](https://linux.do/) —— 真诚、友善、团结、专业的开发者与极客技术社区。感谢社区开放包容的分享氛围，为本项目在 macOS 原生开发与本地优先工具的工程实践上提供了宝贵的灵感与启发。

## 商标声明

文中及代码中提及的 PowerDesigner、SAP HANA、ERwin、Visio、Rational Rose、SIMUL8、Oracle、MySQL、PostgreSQL、SQL Server、Azure DevOps、达梦（DM8）等产品名称与商标均归其各自所有者所有。本项目为独立开发的第三方工具，与上述厂商或组织无任何官方关联或背书关系。
