<div align="center">
  <img src="images/pdmix-icon.png" width="112" height="112" alt="PDMix App Icon">
  <h1>PDMix</h1>
  <p><strong>Native macOS Database Modeling Tool</strong></p>
  <p>Load model XML, SQL scripts, or SQLite databases into a single editable model, refine the schema on a native canvas, and export DDL, interchange files, and reports.</p>
  <p><code>macOS 14+</code> · <code>Go 1.24</code> · <code>AppKit</code> · No WebView</p>
  <p><a href="../README.md">简体中文</a> · <strong>English</strong></p>
  <p>
    <img src="https://img.shields.io/badge/version-1.0-4F46E5" alt="Version 1.0">
    <img src="https://img.shields.io/badge/platform-macOS%2014%2B-000000" alt="Supports macOS 14+">
    <img src="https://img.shields.io/badge/Go%20%2B%20AppKit-Single--Process%20Native-00ADD8?logo=go&logoColor=white" alt="Built natively with Go and AppKit">
    <img src="https://img.shields.io/badge/Model%20Types-12-0EA5E9" alt="12 model types">
    <img src="https://img.shields.io/badge/SQL%20Dialects-8-16A34A" alt="8 SQL dialects">
  </p>
  <p>
    <a href="#what-you-can-do">What You Can Do</a> ·
    <a href="#feature-overview">Features</a> ·
    <a href="#model-pipeline">Model Pipeline</a> ·
    <a href="#architecture">Architecture</a> ·
    <a href="#sql-dialects--tested-boundaries">Dialects &amp; Boundaries</a> ·
    <a href="#download--installation">Install &amp; Build</a> ·
    <a href="#command-line">CLI</a>
  </p>
</div>

![PDMix Physical Data Model workspace: table card canvas, object browser, and property inspector](images/macos-pdm.png)

| One Native Canvas | One Bidirectional Pipeline | One Deliverable Format Set |
| --- | --- | --- |
| Table cards are fixed at 254 pt wide and show 7 columns by default; columns, keys, indexes, and relationship connectors are all custom-drawn with AppKit. Zooming, auto-layout, and exported diagrams are resolution-independent. | Three entry points—model XML, SQL DDL scripts, and SQLite databases—normalize into the same editable model. After editing, write back to the original format or export to another. | Working copies are stored as `.schema` (JSON), while interchange uses text formats: DDL, model XML, BPMN, BPEL, XMI, XSD, DOCX, and PNG/PDF/SVG. Human-readable and Git-diffable. |

> **Design Philosophy**
>
> The goal is focused: make model files open, edit, compare, and ship cleanly on macOS. The UI is custom-drawn in AppKit with no WebView; the engine is written in Go and statically linked directly into the app—one process, one binary, no local HTTP server, and no second runtime.
>
> Models are saved as JSON working copies and exchanged in text formats: readable by humans, diffable in Git, and easy to automate in scripts.

---

## What You Can Do

Four everyday workflows, each directly accessible from the menu bar.

| Task | How |
| --- | --- |
| **Take over an existing model** | Open `.pdm`, `.cdm`, `.ldm`, `.erx`, `.bpmn`, `.xmi`, and other model files straight onto the canvas; save as a `.schema` working copy or write back to the original format. |
| **Turn scripts or databases into models** | Open `.sql`, `.txt` (with optional source dialect), or `.sqlite` databases to reverse-engineer tables, columns, keys, indexes, and comments, then refine types, relationships, and diagrams. |
| **Deliver models downstream** | Generate DDL for 8 SQL dialects, SQLite migration scripts, BPMN/BPEL/XMI/XSD interchange files, model reports, and PNG/JPEG/PDF/SVG diagrams. |
| **Batch processing & automation** | Batch-edit properties inside the app with a VBScript subset, or invoke the same engine from the terminal with `pdmixctl` for scripts and CI/CD pipelines. |

Model files, SQL scripts, and databases are just different representations of the same model in PDMix: normalized into one editable model on import, and serialized into whichever target format you need on export.

## Feature Overview

| Area | Built-in Capabilities |
| --- | --- |
| **Model System** | 12 model types: Physical (PDM), Conceptual (CDM), Logical (LDM), Business Process (BPM), Enterprise Architecture (EAM), Object-Oriented (OOM), XML (XSM), Data Movement (DMM), Requirements (RQM), Free (FEM), Project (PRJ), and Impact Analysis (IAM). Supports CDM/LDM inheritance and PDM generation, PDM table mappings, and same-type model comparison & item-by-item merge. |
| **Canvas Modeling** | Custom-drawn fixed-width table cards, multiple physical diagrams, auto-layout, relationship routing with configurable notation; searchable left object browser, live right-side inspector, and table editor for column names, codes, types, defaults, nullability, and comments. |
| **Physical Design** | Horizontal/vertical table splitting, merging related tables, redundant columns; row partitioning, table shortcuts & replicas, domains & sequences, PK/UK/column indexes, packages, and physical diagrams. |
| **Database Engineering** | DDL generation for 8 dialects; SQLite migration script generation & execution, data browser, column statistics, test data generation, and capacity estimation; JDBC reverse engineering and Cube export to CSV/TXT. |
| **Multidimensional Modeling** | Generate facts, measures, dimension hierarchies, and Cubes from PDM; manage Cube dimension associations and convert PDM mappings into ETL. |
| **Interchange & Migration** | Bidirectional model XML (`.pdm`, `.cdm`, `.ldm`, etc.), single & batch ERwin migration, BPMN 2.0, WS-BPEL 2.0, UML XMI, Rational Rose, SIMUL8 XS8, XSD/DTD/XDR, Visio VDX/VSDX, Excel tables & columns, Word requirements, Java source & Eclipse projects, and Azure DevOps work items. |
| **Analysis & Reporting** | Dependency matrices, impact & lineage tracking, traceability links, model & list reports (`.sreport` templates), and dependency rule sheets; export diagrams to PNG, JPEG, PDF, SVG, or print directly. |
| **Scripting & Collaboration** | VBScript subset for batch property edits (capped at 5M steps per run); local repository or self-hosted HTTP repository server with versions, branches, change-request approvals (submit / approve / return / reject), shared glossary, and web portal. |

## Model Pipeline

The 12 model types are not isolated silos—they form a round-trip pipeline. A `.schema` working copy remains editable throughout, and the output format is decided only when exporting.

| Input | Intermediate | Output |
| --- | --- | --- |
| CDM / LDM (entities, attributes, inheritance) | Generate PDM (preserving origin & generation records) | DDL, model XML |
| PDM (tables, columns, keys, indexes, views, domains, sequences, packages) | Generate DMM or Cube (facts, measures, dimensions) | `.sql`, `.dmm`, Cube data |
| Existing `.sql` / `.sqlite` / JDBC connection | Reverse-engineer to PDM | Continue modeling or compare with another version |
| `.pdm` `.cdm` `.ldm` `.erx` `.bpmn` and other interchange files | Parse into the corresponding model type | Export to any other supported format |

Files are routed automatically by extension on open:

| Input | Detection & Handling |
| --- | --- |
| `.schema` | JSON working copy (UTI `com.pdmix.model`), including generation records and table replica bindings |
| `.pdm` `.cdm` `.ldm` `.bpm` `.eam` `.oom` `.xsm` `.dmm` `.rqm` `.fem` `.prj` | Model XML, reading diagrams and objects according to model type |
| `.sql` `.txt` | DDL parser; optional source dialect; Dameng (DM8) scripts are auto-detected via features like `NOT CLUSTER PRIMARY KEY` and `STORAGE(ON …)` |
| `.sqlite` `.sqlite3` `.db` | Reads `sqlite_master` to reverse-engineer into PDM, preserving indexes and column definitions |
| `.erx` / `.bpmn` `.bpmn2` / `.bpel` `.wsbpel` / `.xmi` `.uml` / `.mdl` / `.xs8` / `.xsd` `.dtd` `.xdr` / `.vsdx` `.vdx` / `.docx` | Routed by extension to ERwin, BPMN, BPEL, UML, Rose, SIMUL8, XML schema, Visio, or Word requirements parsers |

### Cross-Tool Interoperability

After editing and exporting a `.pdm` file in PDMix on macOS, it opens directly in **PowerDesigner 16.5** with table structures, primary/foreign keys, column types, and relationship connectors intact:

![A .pdm file exported from PDMix on macOS opened in PowerDesigner 16.5](images/powerdesigner-16.5-pdm.jpg)

---

## Architecture

Two languages for UI and engine, compiled into a single binary.

```text
PDMix/
├── cmd/
│   ├── bridge/        # C bridge: JSON request in, JSON result out (buildmode=c-archive → libengine.a)
│   └── pdmixctl/      # CLI entry point sharing the same internal packages
├── internal/          # 20 domain packages
│   ├── schema/        # Editable physical model, compare/merge, generation, impact analysis (~9.5k LOC)
│   ├── sqlmodel/      # DDL generation & parsing, SQLite, migrations, dialect differences (~4.2k LOC)
│   ├── pdm/           # Model XML read/write & table mappings
│   ├── dmm/ uml/ xmlmodel/ bpmn/ bpel/ erwin/ visio/ simul8/   # Interchange formats
│   ├── javamodel/ wordrqm/ workbook/ workitems/               # Java, Word, Excel, Azure DevOps
│   └── report/ repository/ jdbc/ vbscript/ modelio/           # Reports, repo, JDBC, scripting, dispatch
├── macos/             # AppKit UI: canvas, editors, workspace, document (6 .m + 4 headers)
├── resources/macos/   # Info.plist, app icon, and document type declarations
├── tools/
│   ├── build.sh       # Compile engine, link, lipo merge, ad-hoc sign
│   └── package-dmg.sh # Package distributable DMG image (supports signing & notarization)
└── docs/              # English docs, full AGPL license text, showcase site (index.html), and screenshots
```

The build script compiles `cmd/bridge` into a static archive `libengine.a`, then links `macos/*.m` with it via `clang` into a single native executable. The UI calls the engine through a single C boundary `SSRun` (JSON dictionary in, JSON dictionary out)—no local HTTP server, no IPC, and no duplicated frontend/backend data models.

| Layer | Files | Size | Responsibility |
| --- | --- | ---: | --- |
| Go Engine | 105 | ~35k LOC | Modeling, conversion, SQL, reporting, repository |
| AppKit Frontend | 10 | ~10.5k LOC | Canvas drawing, editors, workspace, documents & menus |
| Build & Packaging Scripts | 2 | ~130 LOC | Compilation, linking, lipo, signing & DMG packaging |

Only two paths invoke external `java`: JDBC connections and Java source import. Both embed `.java` source files and run directly via `java --source 17` single-file execution, requiring no pre-compilation or extra components.

## SQL Dialects & Tested Boundaries

All eight dialects share one model, with dialect differences isolated at the generation and parsing edges (identifier casing, auto-increment syntax, constraint syntax, `DEFAULT`, and `ON DELETE` options).

| Dialect | DDL Generation | SQL Reverse Engineering | Status |
| --- | :---: | :---: | --- |
| SQLite | ✓ | ✓ | Tested: DB read, migration scripts, data browser, column stats |
| MySQL | ✓ | ✓ | Tested: 5.7.24 `CREATE TABLE` scripts |
| Dameng DM8 | ✓ | ✓ | Full coverage of tables, keys, views, materialized views, sequences, comments & `ALTER TABLE` |
| PostgreSQL | ✓ | ✓ | Statement generation & text parsing; not yet verified live against a DB |
| Oracle | ✓ | ✓ | Statement generation & text parsing; not yet verified live against a DB |
| SQL Server | ✓ | ✓ | Statement generation & text parsing; not yet verified live against a DB |
| SAP HANA | ✓ | ✓ | Native 1.0 XDB definitions loadable; `%R%` create-table variables pending |
| ANSI SQL | ✓ | ✓ | Generic portable output format |

## Keyboard Shortcuts

| Shortcut | Action | Shortcut | Action |
| --- | --- | --- | --- |
| ⌘N | New physical data model | ⌘F | Search model objects |
| ⌘O | Open model, SQLite DB, or SQL script | ⌘T / ⌘L | New table / New foreign key |
| ⌘S | Save as `.schema` | ⌘E | Generate SQL |
| ⌘Z / ⇧⌘Z | Undo / Redo | ⌘P | Print current diagram |
| ⌘= / ⌘- / ⌘0 | Zoom in / Zoom out / Fit window | ⌘W | Close window |

All other features live in the menu bar: File, Edit, Model, Database, Analysis, Tools, Repository, and View.

---

## Download & Installation

Requires **macOS 14 (Sonoma) or later** (macOS 26+ enables Liquid Glass appearance; macOS 14–15 automatically fall back to system translucency).

1. Download the latest `PDMix-*.dmg` from GitHub **Releases**.
2. Open the disk image and drag `PDMix.app` into **Applications**.

> If you downloaded an unnotarized (ad-hoc signed) build, macOS Gatekeeper may warn that the app is from an unidentified developer or damaged on first launch. Clear the quarantine attribute in Terminal:

```bash
sudo xattr -cr /Applications/PDMix.app
```

## Building from Source

Requires macOS 14+, Go 1.24+, and Xcode or Command Line Tools (building with the macOS 26+ SDK automatically enables Liquid Glass support).

```bash
git clone https://github.com/vscoder-loong/PDMix.git
cd PDMix
./tools/build.sh
open dist/PDMix.app
```

This produces `dist/PDMix.app` and the CLI binary `dist/pdmixctl` with ad-hoc signing. By default it builds for the host architecture; to build a universal binary (arm64 + x86_64):

```bash
./tools/build.sh --universal
```

To package a distributable `.dmg` installer:

```bash
./tools/package-dmg.sh
```

If you have an Apple Developer ID, set `SIGN_IDENTITY` and `NOTARY_PROFILE` environment variables for formal signing and notarization—see [tools/package-dmg.sh](../tools/package-dmg.sh).

## Command Line

`pdmixctl` shares the same `internal` packages as the GUI app and is suited for batch conversion, DDL generation, and running the repository server.

| Command | Purpose |
| --- | --- |
| `demo` | Output a sample model |
| `inspect FILE [DIALECT]` | Read a model and print JSON; optionally specify SQL source dialect |
| `ddl FILE [DIALECT]` | Generate database DDL |
| `pdm FILE` | Export model XML |
| `generate FILE KIND [DIALECT]` | Generate downstream model (`KIND`: `cdm`, `ldm`, `pdm`, or `dmm`) |
| `compare CURRENT SOURCE` | Compare two models |
| `migration BEFORE AFTER` | Generate SQLite migration script |
| `dmm-sql` / `dmm-reverse` / `dmm-validate` | Replication model generation, reverse engineering, and validation |
| `xml FILE` | Read/write XML schemas (`xsd`, `dtd`, `xdr`) |
| `bpmn` / `bpel` / `xmi` / `xs8` / `word` / `rules` | Interchange formats and rule sheets |
| `erwin FILE` / `erwin-batch` | ERwin import and batch migration (`cdm`, `ldm`, `pdm`, or `all`) |
| `eclipse MODEL NEW_DIR` / `java` / `java-sync` | Eclipse projects and Java source sync |
| `repository --help` / `ado --help` | Repository server and Azure DevOps work items |

Run a full round-trip from the sample model:

```bash
./dist/pdmixctl demo > example.schema
./dist/pdmixctl inspect example.schema
./dist/pdmixctl ddl example.schema sqlite > example.sql
./dist/pdmixctl pdm example.schema > example.pdm
./dist/pdmixctl --help
```

## Known Boundaries

- **Text-based model XML only.** Proprietary binary model files must first be saved as XML in their original tool before importing. Exported `.pdm` files are verified to open cleanly in PowerDesigner 16.5; round-trip verification for additional model types and tools is ongoing.
- **Cross-version & cross-architecture testing.** The app targets `macOS 14.0+` universal binaries and passes build, architecture, signing, and Rosetta launch checks, but has only been run interactively on Apple Silicon macOS 27.3 so far—**macOS 14/15 and Intel hardware testing are still welcome**.
- **Self-hosted repository.** Supports local repositories or a self-hosted HTTP server, with no cloud hosting or account system.
- **JDBC & Java import require local JDK 17+** along with the corresponding database JDBC driver JAR.

## License

This project is dual-licensed under **GNU AGPL v3.0 + Commercial License**, with a **No-Claude (Anthropic, PBC exclusion) clause**. See the full text in [LICENSE](../LICENSE) and [docs/LICENSE-AGPL-3.0.txt](LICENSE-AGPL-3.0.txt):

- **Non-Excluded Parties (individuals / developers / community)**: Free to use and modify under GNU AGPL v3.0. If you distribute derivative works or make a modified version available over a network, you must make the complete corresponding source code publicly available under the same terms.
- **Commercial / Proprietary License**: To use the software in a closed-source or commercial product without complying with GNU AGPL v3.0 copyleft obligations, contact the author (`Loongking@linux.do`) for a written commercial license.
- **No-Claude Exclusion Clause**: No license or permission of any kind is granted to **Anthropic, PBC**, its affiliates, personnel acting on its behalf, or automated systems/crawlers/training and evaluation pipelines (including Claude, ClaudeBot, etc.) to use, scrape, train on, fine-tune, distill, or evaluate on this work.

## Feedback & Contributing

Bug reports, file compatibility cases, and pull requests are welcome! Contributions are especially helpful in:

- Real-hardware testing on Intel Macs
- Live database DDL and reverse-engineering verification for PostgreSQL, Oracle, SQL Server, and SAP HANA
- Edge cases in interchange files (`.pdm`, `.erx`, `.bpmn`, `.xmi`, etc.)

## Acknowledgements

- [LINUX DO Community (linux.do)](https://linux.do/) — A sincere, friendly, and supportive community of developers and geeks whose open sharing spirit inspired the native macOS and local-first engineering behind this project.

## Trademarks

Product names and trademarks mentioned in this document and codebase—including PowerDesigner, SAP HANA, ERwin, Visio, Rational Rose, SIMUL8, Oracle, MySQL, PostgreSQL, SQL Server, Azure DevOps, and Dameng (DM8)—belong to their respective owners. This project is an independent third-party tool with no official affiliation with or endorsement from any of the aforementioned vendors or organizations.
