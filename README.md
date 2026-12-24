<div align="center">

# AI 材料自动审核工具

**面向工程与运维交付材料的全链路智能审核平台**

[![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go&logoColor=white)](backend-go/go.mod)
[![Vue](https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vuedotjs&logoColor=white)](frontend/package.json)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.7-3178C6?style=flat-square&logo=typescript&logoColor=white)](frontend/package.json)
[![Python](https://img.shields.io/badge/Python-3.9+-3776AB?style=flat-square&logo=python&logoColor=white)](parser-py/requirements.txt)
[![MySQL](https://img.shields.io/badge/MySQL-8.0.32+-4479A1?style=flat-square&logo=mysql&logoColor=white)](docs/schema.sql)

</div>

---

## ✨ 核心特性

- **多格式无损解析**：支持 DOCX / DOC / XLSX / XLS / PPTX / PPT / PDF / 图片及嵌套 ZIP 归档，精确保留页码、段落、表格行列坐标与合并单元格语义，支持扫描件 OCR / 视觉模型识读与复选框（`☑` / `☐`）检测。
- **规则体系与合同关联**：内置通用必审基线（材料齐备、时间链、跨材料矛盾、合同范围），支持专项规则版本管理、审核阶段区分（送签前 / 签章版）与合同条款自动抽取关联。
- **分批原文核验与防幻觉校验**：全量原文分批逐组核验，强制结构化回执与原文偏移校验，绝不截断原文或静默放行未核完批次；支持异常断点续核与单点局部重跑。
- **跨材料交叉筛查**：本地自动完成交付物两两比对、同模板文件族对齐、疑似改名重交识别、巡检时钟倒挂检测及评分表算术自动复算。
- **完整审批与团队协作**：支持个人空间（本地账号）与共享工作区（AD / LDAPS 域账号），涵盖资料库、文档中心、自检报告、正式送审、退回补件与回收站安全清理。
- **单二进制轻量化部署**：Go 单进程内嵌前端静态产物，Python 解析器按需子进程调用，提供麒麟 V10 / Linux 离线打包与部署脚本。

---

## 🏗️ 系统架构

```mermaid
flowchart LR
    UI["Vue 3 + Element Plus<br/>前端工作台"] -->|REST API| API["Go 后端服务<br/>审核引擎 · 规则 · 审批 · 队列"]
    API -->|按需子进程| Parser["Python 解析器<br/>Office / PDF / 表格 / 复选框"]
    API --> DB[("MySQL 8<br/>ma_* 业务与队列表")]
    API --> Store[("本地原件存储<br/>SHA-256 去重")]
    API -->|OpenAI 兼容接口| LLM["大语言模型 / 视觉模型网关"]
```

### 目录结构

```text
.
├── backend-go/        # Go 后端服务、分批审核引擎、表格/复选框/审批逻辑与单测
├── frontend/          # Vue 3 + Vite + TypeScript + Pinia 管理与审阅工作台
├── parser-py/         # Python 文档解析、旧版 Office 转换、表格网格与复选框识别
├── scripts/           # 构建脚本、离线打包工具与 Linux / 麒麟 V10 部署手册
├── tests/             # 全链路合成回归测试与本地模拟模型网关
└── docs/              # 系统架构、API 契约、解析协议与数据库 Schema
```

---

## ⚙️ 审核引擎流程

| 阶段 | 核心能力 | 质量与安全约束 |
|---|---|---|
| **Stage 0 · 解析与建索引** | 文档分段、表格结构/表头映射、评分表算术复算、复选框核验、合同台账提取 | 原文零截断，扫描页与待核表格显式标记，保留精确位置定位 |
| **Stage 1 · 分批原文核验** | 按 1–2 份交付件与独立合同窗口分批，多规则打包核验并生成逐组回执 | 严格上下文预算校验，禁止合同与交付混批，支持断点续核 |
| **Stage 2 · 跨材料筛查** | 全量交付物两两比对、文件族对齐、重复件/孤立件/时钟异常检测 | 纯本地确定性核算（0 模型开销），保留冲突双方原文证据 |
| **Stage 3 · 分层综合判定** | 汇总分段事实与必留反证原文，生成逐点结论与可点击原文引文 | 任何技术缺口、校验失败或容量超限均拦截为 `incomplete`，不静默通过 |

---

## 🚀 快速开始

### 环境要求

- **Go** `1.24+`
- **Node.js** `22+`（含 `npm`）
- **Python** `3.9+`
- **MySQL** `8.0.32+` 或 `8.4`（推荐 `utf8mb4` / `utf8mb4_0900_ai_ci`）

### 1. 准备 Python 解析环境

```bash
python3 -m venv .venv
.venv/bin/python -m pip install -r parser-py/requirements.txt
```

### 2. 启动 Go 后端

```bash
export AUDIT_MYSQL_DSN="audit_user:<password>@tcp(127.0.0.1:3306)/material_audit?charset=utf8mb4"
export AUDIT_MASTER_KEY="$(openssl rand -hex 32)"      # 32 字节主密钥，请妥善备份
export AUDIT_ADMIN_PASSWORD="<8-72位初始管理员密码>"   # 首次初始化后可移除
export AUDIT_PYTHON="$PWD/.venv/bin/python"
export AUDIT_PARSER="$PWD/parser-py/parser_cli.py"
export AUDIT_STORAGE="$PWD/audit-storage"

cd backend-go && go run .
```

> 后端默认监听 `127.0.0.1:8080`，首次启动会自动执行 `ma_*` 建表迁移并初始化管理员账号。

### 3. 启动前端开发服务

```bash
cd frontend
npm ci
npm run dev
```

访问 `http://127.0.0.1:5173`，Vite 会自动将 `/api` 代理至 `127.0.0.1:8080`。登录后可在 **「模型管理」** 中配置任意 OpenAI 兼容模型地址与 API Key（支持在线连通性测试，无需重启服务）。

### 常用环境变量

| 变量 | 说明 | 默认值 |
|---|---|---|
| `AUDIT_MYSQL_DSN` | MySQL 连接串（必填） | — |
| `AUDIT_MASTER_KEY` | 64 位十六进制 AES 主密钥，用于加密模型密钥（必填） | — |
| `AUDIT_ADMIN_USER` / `AUDIT_ADMIN_PASSWORD` | 首次启动初始化的本地管理员账号与密码 | `admin` / — |
| `AUDIT_LISTEN` | 服务监听地址 | `127.0.0.1:8080` |
| `AUDIT_STORAGE` | 原件与运行产物持久化目录 | `./audit-storage` |
| `AUDIT_WORKERS` | 后台并发审核工作协程数 | `2` |
| `AUDIT_AUTH_MODE` | 认证模式：`local`（个人空间）或 `ad`（域账号共享工作区） | `local` |
| `AUDIT_FILE_BATCH` | 是否启用分批审核引擎（`1` 开启 / `0` 回退） | `1` |
| `AUDIT_LOCAL_OCR` | 扫描件本地 Tesseract OCR 开关（`0` 关闭） | 自动检测 |

---

## 🧪 本地测试

```bash
# Go 后端单测与竞态检测
cd backend-go && go test -race ./... && go vet ./...

# 前端类型检查与生产构建
cd frontend && npm run build

# Python 文档解析与复选框单测
.venv/bin/python -B tests/test_parser.py
.venv/bin/python -B tests/test_checkbox_detector.py
```

---

## 📚 相关文档

- [系统架构与数据边界](docs/architecture.md)
- [REST API 契约文档](docs/api-contract.md)
- [文档解析器输入输出协议](docs/parser-protocol.md)
- [MySQL 表结构定义](docs/schema.sql)
- [Linux / 麒麟 V10 离线部署手册](scripts/kylin-v10/部署手册.md)
