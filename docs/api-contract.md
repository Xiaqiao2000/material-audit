# P0 REST 契约 v1

所有路径相对于 /api。所有 ID 为不透明字符串，日期时间为 UTC RFC3339。响应为 {code:0,message:"ok",data:...}，列表 data={items,total,page,page_size}，page 从 1 起，默认 20，最大 100。错误使用对应 HTTP 状态和 {code:"机器码",message:"可读原因",details:{...}}。401 未登录、403 角色不符、404 对象不可见、409 状态冲突、422 输入无效。GET 下载返回二进制。PUT 为局部字段更新。列表接受 q、page、page_size。枚举见下文，未提供的数组按空处理。生产同源，Vite 代理 /api 至 127.0.0.1:8080。

## 请求与后台任务排查

- 应用为每次 API 请求生成独立的 `X-Request-ID` 响应头。错误响应的原有结构保持不变。网页写请求另带可选 `X-Audit-Action-ID`，仅接收 32 位小写十六进制，作为不可信的搜索提示。它不替代身份、服务端编号或 `Idempotency-Key`。浏览器未收到响应头时可按该提示搜索。纯本地展开、输入、切换等不单独上报。
- 任务使用原操作 ID 作为排查编号。审核报告取 `operation_id`，合同草稿和任务记录取 `id`。创建请求的编号随任务保存在操作 JSON 中。复用任务保留原创建编号，新请求在日志中指向同一任务。新字段不参与规则指纹或业务去重。没有新增表。
- `GET /contract-rules/:id` 沿用原有可见范围。按需返回 `model_issues` 和 `model_issues_omitted`。前者仅列最近 60 次异常，后者为已省略的更早异常数。旧任务或无异常时可能不返回。每条包括 `at`、`group`、`groups`、`part`、`attempt`、`duration_ms`、`timeout_sec`、`phase`、`reason`、`message`、`next`、`retries_left`，以及可选 `status`、`first_byte_ms` 和 `delay_ms`。一次调用内 `attempt` 从 1 开始，拆分后的子段单独编号。重发总数使用 `model_retries`。`GET /ai-tasks` 不包含尝试明细。`POST /models/test` 增加 `request_id`，包括 HTTP 成功但连通性或 JSON 测试失败的情况。
- 运行日志按接口记录中文操作名 `action`、内部编号、路由模板、时序、状态和受控分类。后台刷新也会发起查询，不能将接口次数直接当作人工点击次数。成功的健康检查及静态资源不记流水。禁写查询参数、请求与响应正文、提示词、文件名、账号名、网关地址和凭据。使用请求头白名单的代理应转发 `X-Audit-Action-ID`，保留响应头 `X-Request-ID`。操作说明见[运维手册](../scripts/kylin-v10/运维手册.md)。

## 执行审核入口

新建批量审核和资料库新版复核由页面发送 `review_stage=standard`，签章要求按规则核对。历史快照复审、原单补件与旧接口继续保留原阶段语义。新建页忽略链接中传入的签章阶段。批量审核只有一套流程。不选项目时仅自检，首次选正式项目默认勾选自动送审，取消勾选后 `auto_submit=false`。送审设置不影响核验范围。未覆盖规则、不可读合同和补件变更仍须核对。

## 认证与用户

GET /auth/mode 返回 `{mode:"local"|"ad"}`。POST /auth/login 的业务参数为 `{username,password}`，浏览器按下述格式加密提交。成功响应含 `access_token` 和 `user`，后续请求使用 Authorization: Bearer。用户对象含 id、username、display_name、role、status、auth_source（local/ad）和 workspace_mode（personal/shared）。GET /auth/me 返回当前身份，POST /auth/logout 撤销本会话。

员工登录、应急管理员登录、创建用户及重置密码共用以下协议。每次提交先调用 `GET /auth/password-challenge`，返回 `data={challenge,server_public_key}` 且禁止缓存。`challenge` 是一次使用的 24 字节随机值，公钥为 32 字节，均按标准 Base64 编码。

客户端为每次提交生成临时 NaCl box 密钥对，用服务公钥、客户端临时私钥和解码后的 challenge 加密 UTF-8 JSON。密文内含 `challenge`、`action` 和 `body`。其中 `action` 由大写方法、一个空格和后端实际 API 路径组成，例如 `POST /api/auth/login`。外层 JSON 的 `challenge`、`client_public_key` 和 `ciphertext` 均用标准 Base64 编码。

登录和创建账号时，外层另传明文字符串 `username`。密文内的 `body` 只包含其余业务参数，密文内另有同级字段 `username_hash`，值为对该用户名的原始 UTF-8 字节计算 SHA-512 后的标准 Base64。服务端核对摘要后才使用外层用户名。无用户名的重置密码请求沿用三字段格式。服务端也兼容旧客户端将业务参数全部密封的三字段请求。受保护路由照常携带操作者的会话。

挑战有效期 120 秒。HTTP 直接提交普通密码返回 422 `password_envelope_required`，密文无效、过期或已使用返回 422 `invalid_password_envelope`。一次请求上限 32 KiB，超出返回 413；待用挑战达到额度时返回 429。直接连接 Go TLS 端口的 API 客户端可以使用普通 JSON 格式。网页在 HTTP 和 HTTPS 下均使用密文格式。

AD 模式下，员工使用短域账号登录。首次核验成功的新账号默认为共享区普通成员（user），已预授权的人员按预设角色激活。普通成员、项目经理（manager）、系统管理员（admin）均使用 POST /auth/login。部署指定的本地管理员可通过同一接口登录，也兼容 POST /auth/admin/login。其他账号只走域认证。域密码和员工姓名在企业目录维护。GET /admin/users 支持按 status、role 和 q 分页查询，q 匹配账号、姓名或部门。PUT /admin/users/:id 可调整域成员角色或状态，后续请求立即按当前权限执行。身份凭据无效返回 401，目录服务故障返回 503，触发尝试限额返回 429 和 Retry-After。

本地模式保留管理员 GET/POST /admin/users、PUT /admin/users/:id 和 POST /admin/users/:id/reset-password。用户可用 PUT /auth/me 修改显示名。本地账号的密码重置由管理员办理。业务数据以个人账号为范围。

本地账号按 UTF-8 字节数校验密码，超过 72 字节的登录输入会被拒绝。域账号密码原样交给目录服务校验。接口返回的用户、项目、审批和资料标识须原样使用，请勿改变大小写。

## 批量导入与赋权

仅在用系统管理员可操作。通过 `GET /admin/users/import/template` 下载工作簿。上传使用 `multipart/form-data`，字段 `file` 只接受一份不超过 2 MiB 的 `.xlsx` 文件。只读取「人员导入」工作表第 2 至 1001 行。「示例与说明」页供参考。

| 表头 | 填写要求 |
|---|---|
| 账号 | 必填文本。使用短域账号或本地账号，按不区分大小写的方式判重，重复行报错。 |
| 姓名 | 新增本地人员必填，已有本地人员留空保留原值。域账号姓名取自目录。 |
| 角色 | 必填。普通成员、项目经理、系统管理员三选一。授予经理资格不绑定项目。 |
| 部门 | 可选。留空保留原值，仅供管理查询。 |

1. `POST /admin/users/import?mode=preview` 只读预览，返回 `rows` 及 `created,updated,unchanged,errors,admin_changes` 计数。每行含原表行号、账号、姓名、部门、角色、变更前的值、处理动作和错误原因。本人、应急管理员、保留或停用账号、来源冲突、重复账号及公式等均须先处理。不得提交密码。筛选错误行或管理员权限变更只影响当前预览。
2. 零错误时返回有效期 15 分钟的 `preview_key`。`POST /admin/users/import?mode=commit` 须再次上传同一文件和该值。涉及授予或收回系统管理员权限还须传 `confirm_admin=true`。服务端在事务中重算方案，校验操作者、登录模式、文件和人员状态。预览失效返回 409，缺少管理员确认返回 422。任一变更失败则整批回滚。
3. 成功返回 `batch_id,created,updated,unchanged`。角色变更使该账号的旧会话失效。新增人员为 `pending`，域账号须首次认证成功，本地账号须由管理员重置密码。待激活人员无法签批，也不会出现在在用经理列表。

## 个人 AI 任务

`GET /ai-tasks` 返回 `data.items`，按当前工作区和本人身份列出排队及运行中的任务。加 `recent=1` 可附带最近提交且已结束的 12 项。回收站记录不参与。共享工作区按实际发起人筛选。任务轮询不延长登录会话。

每项含 `id,type,title,status,created_at,updated_at`。批量审核、复审和重跑可带 `audit_id`，仍关联文档的单文档审核可带 `document_id`。任务进度由实际阶段决定。

- 解析和重解析使用 `parse_progress`，见下文。合同提取和单文档使用 `done,total` 表示组数或段数。批量任务使用 `stage,percent,done_points,total_points`。审核点全部完成后仍可能处于生成报告阶段。
- 运行时可带 `server_time,model_waiting,model_running,model_since,model_updated_at,model_retries`。等待和调用数由当前服务进程提供。总量未知时不推算百分比。终态可带 `elapsed_ms,finished_at`。
- 暂时断网、408、429 或服务端错误时，页面可重查任务状态。恢复过程中不重新提交原操作。

合同提取收到 `finish_reason=length` 时丢弃不完整结果。若仍有重试额度，仅把本组按原文段落拆为两部分。单段过长时优先沿句界拆分，引用位置仍相对原始段落。每条路径每拆一次消耗一级重试额度，最多拆两级，子段依次处理，不提高并发数。关闭重试时不自动拆分。每次实际补发计入 `model_retries`。空响应、拒绝、格式错误与图片识读沿用各自处理方式。

`done,total` 仍按原组计数。两个子段均完成后才记一组。失败时不开放确认。使用同一工作区、项目、资料版本、解析结果、规则基线、提示词和相同提取参数重新提交，可复用已完成组及已完成的子段。改变 `max_tokens` 会重新计算分组及缓存指纹。

## 资料

GET/POST /folders，PUT/DELETE /folders/:id。字段 {id,name,parent_id,kind:"folder"|"collection"}，根 parent_id 为空字符串。删除非空目录返回 409，消息列出当前层的文件和子目录数量。details.file_count 和 details.subfolder_count 只统计直接子项，子材料集计入子目录。GET /materials 分页，支持 folder_id、purpose、tag_id、parse_status、q、archive_name、from、to。资料对象 {id,name,folder_id,purpose,tag_ids,notes,parse_status,sha256,size,archive_path,archive_name,revision_id,parse_version_id,pages,char_count,warnings,created_at}。用途可为 contract、supplement、delivery 或自定义细分用途。
资料管理可按 readability 筛选（readable、partial、unreadable、attention）。GET /materials 加 include_suggestions=1 时，suggestion_ids 给出当前筛选条件下所有页有待采纳建议的资料 ID。
POST /materials/adopt-suggestions 接收 {material_ids:[...]}，按资料本身的建议更新用途、追加有效组件标签，保留已有标签及合同、补充协议用途。返回 {applied,skipped}，按去重后的份数统计。重复提交已处理项记为 skipped。空列表返回 422，含失效或不属本人的 ID 返回 404，整批撤销。
POST /materials/upload 为 multipart，多次 files 字段；可选 folder_id、purpose、relative_paths（按文件顺序的 JSON 字符串数组），相同目录同名但内容变化产生新修订。202 → {operation_id,files:[{material_id,name,status}]}。GET /records/:operation_id 轮询，data.files=[{material_id,name,archive_path,status,action,message}]，action 为 created/reused/revised/failed；返回 material_ids 和 status。顶层 ZIP 可下载，成员保留来源路径。解析状态 queued/parsing/parsed/parsed_with_warning/raw_only/failed。
解析进度使用现有任务查询。资料列表和详情在排队或解析时返回可选的 `parse_operation_id`，刷新后按此 ID 恢复轮询，同一批资料共用一次查询。ZIP 内的扫描件处理期间，该 ID 挂在来源包上。

`GET /records/:operation_id` 在上传或重解析运行时可返回 `parse_progress`。其中 `material_id` 为当前上传的资料或来源包，`file_name` 为当前文件或包内成员，`stage` 为 extracting（提取正文或渲染）、vision（视觉识读）、ocr（文字识读）或 saving（保存结果）。`page` 是从 1 开始的原件页号，Office 内嵌图按引用次序编号，`pages` 是原件总页数。页号为 0 表示当前阶段没有正在识读的页。进度条使用 `processed_scans / scan_pages`，分母只计需识读的页面或内嵌图片。分子中有 `review_scans` 页尚需人工复核。混合 PDF 中原件页号可能跳跃，不能用作已完成页数。`updated_at` 是该文件最近一次阶段或页码变化的 UTC 时间。任务结束后以文件状态和 `readability` 为准，服务不保留实时计数。查询中断时只重试查询，不重复提交资料。

GET/PUT/DELETE /materials/:id；PUT 支持 name,folder_id,purpose,tag_ids,notes。POST /materials/:id/reparse → {operation_id}。GET /materials/:id/download。GET /materials/:id/text 返回 {items:[Segment],total,page,page_size,parse_version_id}。Segment={id,text,locator_type,locator_label,locator_meta,parse_source}。批量移动、打标和移除可逐条走同一接口，逐文件反馈。

单页重试使用 `POST /materials/:id/pages/:page/reparse`，请求体为 `{"parse_version_id":"当前版本对应的 ID"}`，返回 202 和 `operation_id`。仅允许 PDF 中当前待复核的物理页号（从 1 开始），已确认空白的页需先撤销确认。若版本已变化或已有任务则返回 409。未指定版本、页码无效或缺少默认视觉模型时返回 422。单页任务通过 `GET /records/:operation_id` 跟踪，`retry_page` 指定目标页，提交页图前校验页码及图像数量。仅在视觉模型返回完整文字并通过勾选清单校验后新增解析版本，并保留其他页、已确认的空白页、原件及历史报告。失败或中断则保留上版文字及待复核状态，任务中可查看失败原因。整份重新解析继续使用原接口。

同一位置的目录不能重名，也不能移入自身或自己的子目录。资料改名、移动时，同一目录下同来源同名返回 409，冲突时不保存本次其他字段。改名不能在 ZIP 和普通文件之间转换。重复上传同一份原件时，明确指定的用途会更新，未指定时保留原用途。

### 复选框证据与完整性

- 新解析的文件带 `checkbox_review={version:1,checked,unchecked,unknown,unlocated?,pending_images?}`。计数和图像协议见 [文档解析 CLI](parser-protocol.md)。`GET /materials/:id/text` 与审核快照正文均沿用 `Segment`，其中 `locator_meta.checkboxes[]` 按正文顺序提供 `offset,state,source` 和可用的行列或控件位置。`offset` 是段内从零计的 Unicode 字符偏移。图像有未核实选项时，保留的文字还可带 `locator_meta.checkbox_pending=true`。
- 兼容扩展字段包括 `pending_pages`（待核物理页号数组）、`pending_items`（已定位但仍不确定的选项数）、`confirmed`（含人工标为无法辨认的操作结果）、`can_redetect`。页数、图片数和选项数分开统计。旧记录缺少定位时可根据原有识读告警和 `pending_images` 提示页数或幅数，不推算控件数量。
- 文件、审核详情、`coverage`、逐份覆盖明细、任务和记录按适用范围提供 `checkbox_state`。`complete` 仅表示未发现待核选项，`pending` 表示状态不明、定位或清单有缺口，`legacy` 表示旧解析缺少这项检查。多份材料取待核优先，其次旧版。存量 Office、PDF、HTML 和图片缺少选项检查版本时，读接口追加提醒。历史审核任务缺少该项统计时不展示满进度。原解析、历史判定和签批快照不回写。
- 逐段请求在有控件的切片上携带 `checkbox_count` 和 `position`。每条 `reviews[]` 须回传等长 `selections` 字符串，用 `1`、`0`、`?` 依次表示勾选、未勾选和不明。程序逐位核对，缺失、翻转、错序或引文截断选项时拒收该批。有效记录随 `review_parts[].selections` 展示。重试用相同协议校验冻结输入。历史初筛沿用初筛限制，不生成独立逐片核验凭证。
- 无法确认选项时仍可核对可读原文，`summary.manual_review_required=true`，文件进入 `manual_review_files`。技术缺口不能计为全文核验完成，不显示 100%，不自动送审。常规人工送审仍遵守原有权限和审批约束，相关文件在经理复核清单中单列。全部未勾选属于已读取的状态，不能直接推出业务结论。缺项或存疑等有效判断与技术完成度分开统计。
- 对于 `复选框待核（识读）` 的 PDF 页，可重试该页，不能通过确认为空白页清除。单页替换要求文字与状态清单都通过校验。同一份原件重新解析后生成新解析版。补审沿用旧快照，需要新内容时请另行发起审核。系统不自动重读或外发存量原件。

### 扫描件疑点确认

沿用业务鉴权和当前工作区，以下路径同样省略 `/api`。仅允许当前材料解析版本的选项。扫描 PDF、独立图片可按原件定位，Office 原生控件沿用原流程。

| 方法和路径 | 约定 |
| --- | --- |
| `GET /materials/:id/checkbox-review` | 可带 `?parse_version_id=` 校验版本，省略时读取当前版本。返回 `parse_version_id,checkbox_review,can_redetect,items[]`。 |
| `GET /materials/:id/checkbox-review/:item/preview` | 必传 `?parse_version_id=`。校验原件 SHA-256，仅按服务端保存的位置渲染对应页局部 PNG。响应使用 `Cache-Control: private, no-store` 和 `X-Content-Type-Options: nosniff`。客户端带鉴权头请求 Blob，切换或关闭时释放 URL。 |
| `PUT /materials/:id/checkbox-review/:item` | 传 `{"parse_version_id":"当前版本","action":"confirm","state":"checked"}`。`state` 可取 `checked`、`unchecked`、`unreadable`。撤销传 `action=revoke`，不带状态。不可提交正文、选项名或坐标。返回更新后的材料详情，下一次写入使用新的版本。 |
| `POST /materials/:id/checkbox-review/retry` | 传 `{"parse_version_id":"当前版本"}`，返回 202 和 `operation_id`，经 `GET /records/:operation_id` 跟踪。仅重算待核且没有人工结论的页。 |

- `items[]` 提供 `id,page,reason_code,reason,source,state,can_preview,can_confirm,can_revoke`。能定位时还可带 `bbox,label,context,machine_state,confirmed_by,confirmed_at`。`unbound_region` 仅可预览，`inventory_gap` 提示整页重新识读，均不接受直接赋值。
- 确认和撤销在工作区事务内复核当前材料、原件、解析版本及选项。并发写入仅首个有效，旧版本、解析中或操作冲突返回 409，其他工作区或无效选项返回 404，缺必填参数或无效状态返回 422。局部预览同时最多 2 个，繁忙返回 429。
- 新解析版本保存操作人、时间、操作及上版引用。人工 `unreadable` 对应正文待核标记和 `unknown`，保留送审阻断。撤销恢复待核。人工确认页不接受单页重试，有人工结论时禁止整份覆盖。替换原件不继承旧确认。独立告警和有效空白页确认保留。
- 按规则核对互斥、必选、异常及跨材料整改证据。清单缺失或状态未定时，相关引文不能单独或混同其他证据证明合格或支持评分，其他可读正文继续逐段审核。

## 规则

GET/POST /tags，PUT/DELETE /tags/:id。{id,name,keywords:string[],description,status:"active"|"disabled",is_global,can_delete}。DELETE 只删除未使用的自建标签，服务器在提交时复核，受保护或已有使用记录时返回 409。已使用的自建标签及预置组件标签通过 PUT 提交 {"status":"disabled"} 停用，通用标签受保护。文件标记、保存的标签建议与规则版本会留下使用记录。GET /rule-versions?tag_id=，POST /rule-versions {tag_id,name,clone_from_id?}，GET/PUT/DELETE /rule-versions/:id；POST /rule-versions/:id/publish 或 /disable。{id,tag_id,name,status:"draft"|"published"|"archived"|"disabled",is_latest,can_delete}。PUT 仅草稿改名。DELETE 仅接受可删除的草稿或已停用非当前版本。GET/POST /rule-versions/:id/points；PUT/DELETE /points/:id。GET /rules/mandatory → {items:[Point]} 当前通用强制点。Point={id,version_id,code,title,rule_type:"mandatory"|"custom",category,standard,contract_basis,requires_contract_basis,severity:"critical"|"major"|"normal"|"info",suggestion}。已发布内容只读。

仅已发布和已归档版本可停用。当前通用版须先发布后继。删除前服务端在同一事务重新校验，禁删时返回 409。停用版本和所属点成组移出管理、克隆与新审核，历史报告、旧点标识和依据保留，原草稿删除逻辑不变。原始通用基线受保护。历史通用克隆须能唯一确定最早版和当前有效后继，且双方四条内置必审均完整，否则保守禁删。旧响应无 `can_delete` 时页面只允许删除草稿。

### Excel 导入审核规则

入口在「审核规则管理 → 导入审核规则」，与当前工作区的手工维护权限一致。导入只创建草稿或向已有草稿追加新编号，确认发布仍是单独操作。项目专用规则请选择项目对应的组件标签。发布通用版本至少需要一条强制审核点。

- `GET /rules/import/template` 下载带示例的离线 Excel 模板。只读取「审核规则」页，也接受只有一张数据表的现有文件。首行至少包含「要点编号、要点标题、判定标准」，每列最多 255 字。可选列为分类、规则类型、严重程度、要求关联合同依据、合同依据说明、取证说明、整改建议。默认自定义、一般、不要求关联合同依据。可导入不超过 2 MiB、1000 条的 `.xlsx`。编号建议按文本填写，不能含空白。请去掉公式、隐藏行列、外部链接和宏。
- `POST /rules/import?mode=preview` 以 multipart 提交 `file`、`tag_id` 和 `version_id`（追加到已有草稿）或 `version_name`（新建草稿，1 至 64 字），两个版本参数二选一。只读返回 `tag_id, tag_name, version_id, version_name, existing, created, errors, rows`。每行含表格行号 `row`、审核点字段和 `error`。表内重复或与目标草稿重复的编号按不区分大小写报错。有错误时整批禁止提交，无错误时另返回有效期 15 分钟的 `preview_key`。
- `POST /rules/import?mode=commit` 提交同一文件、目标和 `preview_key`。服务端在事务内复核预览人、文件、标签和草稿内容。过期、重复提交、草稿改动或已发布时需重新预览。成功返回 `tag_id, version_id, created`。不覆盖原有审核点，不改变已发布版本。

### 合同规则提示词模板

「审核规则管理 → 合同规则提示词模板」和「合同规则待确认」进入同一管理页。模板只用于合同、补充协议提取，与模型的审核职责分开。沿用审核规则管理权限，个人工作区仅当前账号可维护和使用，团队工作区由成员共同维护。团队变更在同一事务记录操作人和模板标识、名称，不写正文。无需新建表。

- `GET /contract-rule-templates` 返回 `{scope, protocol, items:[{id, name, content, builtin, modified, revision}]}`。内置 `general`、`delivery`、`maintenance` 可改正文，`modified` 表示存在正文覆盖。`custom` 保留为空白的单次自定义选项，不可管理。自建模板有独立 ID。
- `POST /contract-rule-templates` 提交 `{scope, name, content}` 新建或另存。名称去掉首尾空白后为 1 至 80 字，不能含控制字符，工作区内与其他模板不区分大小写判重。正文为 1 至 8000 字，不得全空白或含空字符，保留原始空格及换行。
- `PUT /contract-rule-templates/:id` 提交 `{scope, revision, name, content}`，内置名称保持原值。仅自建模板可改名或通过 `DELETE /contract-rule-templates/:id` 删除。仅内置模板可通过 `POST /contract-rule-templates/:id/restore` 恢复到程序内置正文。删除、恢复均提交 JSON `{scope, revision}`。
- 写入返回最新列表及目标 `id`。工作区由服务端决定，写入必须回传读取到的 `scope`（`personal` 或 `shared`），已有模板必须原样回传 `revision`。范围不一致、版本过期或重名返回 409，已删除或不可见的写入目标返回 404。恢复后会生成新版本，旧页面不能覆盖。遇到冲突可将本地编辑另存为新模板，或刷新后重做。

### 合同生成与确认

`POST /contract-rules` 和上传表单的 `contract_rule_options` 均接受 `extraction_prompt: {template_id, revision?, content?}`。缺省使用当前工作区默认模板（`delivery`「精简履约验收（送签前）」，模板列表项带可选 `default: true`）。选模板不传正文时读取已保存版本，传入正文仅影响本次生成。`custom` 必须传正文。前端提交当前版本，过期返回 409，生成窗口可「刷新模板」。旧调用仍可省略版本。精简履约验收（`delivery`）内置正文按验收决定分为 `mandatory`（本期必审）、`conditional`（条件触发）、`review_needed`（待确认）、`reference`（仅供参考）四档，保留明确人员数量/岗位/驻场/每班人数及上下限（支持中文数字），不将人员纪律/简历/资质泛化为独立必审，普通保密/知识产权/付款/管理/后续签章等参考条款默认折叠免逐条确认（可恢复，未恢复默认忽略不入审）。

合同规则行支持向后兼容可选字段：`review_tier`、`tier_reason`、`verification_issues`、`verification_codes`、`citations`（跨组同义务合并保留的多处原文定位）、`merged_count`。后端逐行校验引文支撑（防凭空添加数字/交付物/签字盖章及按需变固定），未通过项置 `verified=false` 且禁止自动或手工采纳入审；跨组/正文附件同一义务在对象、频率（如每季/每季度）、触发条件、数值、冲突状态与规则归属一致时合并并保留全部引文与已有规则关联，同段同引文不同标准绝不吞并。确认接口中未传决定的 `reference` 折叠项安全默认记为 `ignore`，活跃非参考项仍须逐项明确决定。

服务端以正文、两个换行符、只读的 `protocol` 拼接完整系统提示词，不采用客户端自填的协议或系统提示词。证据、逐字引文与输出要求固定。提交上传或生成时冻结模板标识、名称、正文、完整提示词。模板后续修改、恢复或删除均不改变在途任务、历史草稿和证据。未保存快照的历史任务仍使用旧版固定提示词。

比对结果按本版的原始顺序编号。右上角按钮按类别筛选，未通过校验的候选单列为「待核实」。选择「全部」后搜索 `#8` 可定位本版第 8 条。项目经理在对照表右侧点「采纳」「修改」或「忽略」，再点同一按钮取消。修改时可调整标准与比对关系，冲突需填写处理依据。引用或关联校验未通过的候选只能忽略，可另行核对原文后手动补录。最终点击「确认项目规则」后才生效。

### 已采纳合同条款转入组件规则库

项目经理确认后，项目规则继续按所选项目与合同版本生效。需要作为组件审核点复用时，在「合同规则待确认」的已确认详情点「转入审核规则库」。详情的 `own_workspace` 表示当前工作区是否为合同规则发起方。跨账号受指派的个人经理只能在原有授权内查看、确认，不能把他人工作区的合同转入个人库。团队工作区沿用共同维护权限，提交记录实际操作人、目标版本，不在流水中记录原文。

- `POST /contract-rules/:id/transfer?mode=preview` 提交 JSON `{tag_id, version_id?, version_name?, rows:[{id, merge_point_id?}]}`。指定启用中的非全局组件。已有草稿 ID 和新建空白草稿名称（1 至 64 字）二选一。需要沿用已发布规则时可先在「审核规则管理」克隆为草稿。仅允许本次确认中引文已核验的采纳、修改后采纳及人工补录条款。标准和引文取自服务端的已确认记录。
- 预览返回 `{tag_id, tag_name, version_id, version_name, existing, created, merged, skipped, rows, preview_key?}`。明细 `{id, row, title, code, standard, action, message, merge_point_id?}` 使用原条款序号与最终标准。`create` 新增自定义可选审核点，分类「合同履约」，严重程度「重大」。`merge` 只在显式指定同草稿审核点时追加标准，保留既有配置并要求关联合同依据。同一来源或标题与标准完全相同（区分大小写）时 `skip`，同名不同标准和原冲突提示复核。无可写变动不签发凭证。
- `POST /contract-rules/:id/transfer?mode=commit` 在同一请求体上添加 `preview_key`。凭证有效期 15 分钟，绑定操作人、工作区、确认记录、选择和目标。事务内复算，凭证失效、重复提交或目标已发生变化时须重新预览。成功返回 `{tag_id, version_id, created, merged, skipped}`。只写草稿，另行核对及发布，不修改项目确认记录。
- 目标审核点的只读 `contract_sources:[{draft_id,row_id,row,contract_name,locator_label,quote,standard}]` 供规则管理页追溯来源。编辑草稿审核点时 `PUT /points/:id` 可附上次读取的 `updated_at` 作为 `expected_updated_at`，发现并发修改返回 409。发布前请核实标准是否适合其他项目。审核快照不携带上述来源原文，合同依据仍取自当前审核。若同一项目、同一合同的新增标准已经完整保留在所选组件点上，则在该点关联本次合同证据，不再为该新增条款另建审核点。

## 模型

GET/POST /models，GET/PUT/DELETE /models/:id，POST /models/test。新增网关传 `{url, api_key}`，其中 `url` 为完整推理接口地址。可选 `name`、`model_id`；名称默认取网关主机名，未指定模型 ID 时请求体省略 `model`。历史 `base_url` 配置沿用原 API 前缀拼接 `/chat/completions`。返回模型 {id,name,provider,base_url,url?,model_id,capabilities:{supports_text,supports_vision,supports_embedding},is_default_audit,is_default_vision,enabled,temperature,max_tokens,context_window,timeout_sec,max_retries,max_concurrency,supports_json_mode,has_api_key}。编辑和表单测试可用原密钥，变更请求地址须重填。测试传表单（编辑时加 `config_id`）或 `{model_id:配置记录ID}`，返回 {ok,latency_ms,json_ok,message}。所有工作区成员均可配置和测试 HTTP(S) 网关，保存后新请求直接使用该地址，无需重启。网关请求不跟随重定向。

模型的 `audit_role` 保存 `{name, content}` 正文副本，新增时省略采用「交付材料审核.md」，部分更新时省略沿用原值。GET /audit-roles 分页返回内置及当前工作区的职责文件，每项含 `{id, name, content, builtin}`。POST /audit-roles 接受 `{name, content}`，将文件存入当前工作区，同名返回 409。正文为纯文本 Markdown，保留换行，限 8000 个 Unicode 字符。审核任务冻结职责，报告详情的 `model.audit_role` 可查看当时的正文。局部重跑沿用父报告快照，新复审读取当前模型配置。历史报告没有职责字段时，重跑沿用原内置提示词。

模型配置的能力、启用状态和默认标记使用布尔值。`temperature` 为 0 至 2 的数字。以下参数须为整数。`max_tokens` 为 1 至 131072，且须小于 `context_window`（256 至 2000000）。`timeout_sec` 为 1 至 600，`max_retries` 为 0 至 5，`max_concurrency` 为 1 至 32。超范围或类型错误时返回 422。

模型可选字段 `text_protocol` 只接受 `stream`（流式）或 `standard`（非流式）。其他值返回 422。部分更新省略该字段保留原设置。查询返回解析后的调用方式与原始配置值，密钥不回显。未指定方式的已有通用文本模型和 API 新增通用文本模型默认按流式执行。纯视觉配置及官方 DeepSeek Flash 专用端点保留标准默认。站点设置 `AUDIT_DEFAULT_TEXT_PROTOCOL=standard` 可改变未指定方式时的默认值。升级不改库，已保存的任务快照缺少此字段时沿用原非流式行为。

流式用于文本连接测试、新合同规则提取和新文本审核。按请求副本将并发设为 1，`max_tokens` 取 16384 与 `context_window` 一半向下取整的较小值。网关请求传 `stream=true`、`extra_body.enable_thinking=true`、`stream_options.include_usage=true`、`timeout=600`，不传 `response_format` 与 `temperature`。客户端限制单次空闲 630 秒、总计 900 秒。仅拼接首个候选的 `delta.content`，识别用量和 `[DONE]`，只接受完整的单个 JSON 对象或其 Markdown 代码块。推理内容只计时计数。连接测试只尝试一次，业务重试仍受原有预算约束。视觉识读和历史初筛保留原专用请求。

## 审核

从资料库选取 ZIP 时，规则推荐、初次审核和按资料库复审均按当前 ZIP 修订展开成员并去重。旧包成员归属无法确认或成员已改版时，接口返回 409，并提示重新解析原包或单独选择成员。按原报告快照复审继续读取原版本。

POST /audits/recommend 输入 {contract_material_ids:[],material_ids:[],folder_ids?:[]}。→ {material_count,contract_count,archive_count,source_archive_names,contract_files,global_mandatory_points,matched_tags:[{tag_id,tag_name,confidence,match_reasons,recommended_version_id,available_versions,mandatory_points,custom_points}]}。手动切换版本使用 GET /rule-versions/:id/points。全局强制独立装载。专项推荐中两种列表沿用库内分类，页面将两者合并供逐项勾选。

推荐、批量报告详情与审核记录列表统一在展开目录、ZIP 成员、合同归类和按材料 ID 去重后计数。`material_count` 是验收文件数，`contract_count` 是合同依据文件数，均不含压缩包。`archive_count` 是两组内保留的 ZIP 原件数，包含内层 ZIP。仅选一个已解压成员时，保留来源名称但不增加包数。文件数量不保证解析成功，仍需查看解析状态和人工核对提示。识别到标签且没有已发布版本时，该专项未覆盖，不能将匹配分数作为已应用规则的依据。
POST /audits 输入 {title,notes,contract_material_ids,material_ids,folder_ids?,selections:[{tag_id,version_id,selection_mode?,point_ids:[]}],model_id}。通用必审由服务端补齐。无合同可提交，至少一个验收材料，模型须可用。POST /audits/:id/retry {point_ids:[]} 仅用于已有逐条原文比对机制且已核验全部可读段落的报告，省略或空数组默认重跑未完成点。局部重跑继承父任务或其原审批的项目，指定其他项目返回 409。仅自检且尚未送审的报告继续自检，已有同项目审批链的报告可提交新版，显式传入 auto_submit 时按提交值处理。POST /audits/:id/reaudit {title?,selections,model_id}，从父报告原解析快照复审。资料库入口可用 POST /audits 加 mode:"reaudit" 发起无父报告的全量复审。
三种创建请求须带 Idempotency-Key；202 → {audit_id,operation_id,idempotent_replay:false}，相同请求重放 200，同键异体 409。规则失效返回 details.invalid_version_ids / invalid_point_ids。

新审核和整批复审使用 `selections[].point_ids`。每个标签至多一个有效发布或归档版本，重复 ID 只核验一次。服务端始终装载当前发布的通用必审。

- 新页面的专项传 `selection_mode="explicit"` 和完整的 `point_ids` 数组。库内 `mandatory` 和 `custom` 都只纳入选中项。空数组保留版本供合同基准校验，专项选择为零。版本快照保留 `selection_mode` 和原始分类。缺少数组、传入其他模式或给通用组指定模式均返回 422。
- 未指定模式的旧客户端、合同基准提取仍按原协议补齐选中专项版本的强制项，另按 ID 纳入自选项。新版界面及后端须成套切换，回退时须刷新页面。旧后端会忽略新字段并自动补齐专项强制项。

通用自选从 `global_mandatory_points` 或 `/rules/mandatory` 对应的 `version_id` 读取点列表。选择时以通用标签和该版本提交自选 ID，不重复冻结通用版本。只接受当前工作区通用标签的最新发布版，通用必审 ID 不应传入，传入返回 422。无通用自选可省略该组。停用、版本不匹配、跨版本点或无效点返回 409，客户端须核对当前有效选择。工作区及项目权限仍由服务端检查。

基础规则冻结后沿用原有项目合同合并逻辑。经理已确认且命中本次合同修订的条款可能补回对应的核验项或增加项目合同项。报告中的 `points` 为实际核验范围。局部重跑和断点补审继续使用原有冻结范围，不使用本次自选配置。

GET /audits/:id/progress → {status,stage,stage_label,percent?,done_points,total_points,coverage_state,rule_review_state,reviewed_segments?,total_segments?,reviewed_files?,total_files?,updated_at,poll_after_ms,error_message}。POST /audits/:id/cancel。status=queued/running/completed/partial_success/failed/cancelled/interrupted。终态停轮询。
GET /audits/:id → {id,title,mode,notes,status,operation_id,parent_audit_id,parent_audit,source_upload_operations,child_audits,created_at,finished_at,materials,contracts,rule_versions,points,model,summary,results,cross_findings,non_contract_items}。summary 使用 verdict 名计数。results 每项 {point_id,code,title,category,rule_type,severity,verdict,method,text_source?,reason,suggestion,reason_detail?,suggestion_detail?,reason_needs_expand?,suggestion_needs_expand?,contract_basis,diagnostic_code,citations:[]}。verdict=pass/fail/missing/doubt/not_applicable/incomplete。method=rule/ai/unverified。取消、服务中断或任务失败后，已完成项保留原结果，其余项记为 incomplete/unverified。先补齐缺失的全文记录，再按需局部重跑。Citation={snapshot_file_id,display_filename,archive_path,parse_version_id,segment_id,start,end,locator_type,locator_label,locator_meta,quote,parse_source}，偏移按 Unicode 码点。专项发现沿用结果的 point_id、title、citations、文案、来源及展开标记。新结果以 text_source 区分 model（未经改写的模型回复）、rule（规则结果）和 diagnostic（系统诊断）。单批模型结果的 reason、suggestion 及可选的 reason_detail、suggestion_detail 逐字保留，多批合并见下文。首屏问题和改法各用一句，最多 45 个 Unicode 字符。多句或超长时以对应的 *_needs_expand=true 提示展开。通过和不适用默认隐藏建议。历史报告可能没有来源、详情或展开标记。parent_audit 可空或 {id,title?,is_deleted,is_purged}。GET /audits/:id/lineage → {items:[{id,title,parent_audit_id,mode,status,is_deleted,is_purged}]}。
GET /audits/:id/snapshots/:file_id/text 支持 segment_id 精准定位或分页，形同资料 text；/download 返回原件。file_id 为报告所属快照文件 ID，同一原件重解析也不会改变历史数据。下载均用带鉴权请求，响应 attachment + nosniff。

### 批量审核进行中查看结果

v4 至 v6 批次、同类复审及按对应版本核验的重跑，在 `GET /audits/:id/progress` 和 `GET /audits/:id` 顶层同时提供以下可选字段。历史记录缺字段时保持原显示和终态刷新逻辑，不补造历史进度。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `results_version` | 非负整数 | 新任务从 0 开始，继续审核从原尝试版本加 1 起步。每条规则首次落盘核定结果或失败状态时递增，单次提交多条可跳号。读取进度、部分窗口回执和分段检查点不递增。 |
| `point_states` | 数组 | 按本次冻结的审核点顺序返回 `{point_id,state}`。局部重跑只列本次选中的点，合并视图中的沿用项不进入此数组。 |
| `remaining_points` | 非负整数 | 本次尚未取得完整综合回执的规则数，含失败项。与覆盖统计中可能包含沿用项的 `total_points` 区分。 |
| `pending_tables` | 非负整数 | 当前已发现且状态未完成的物理表格数，包括处理中和待核表。识别前为 0，不代表没有表。取证批数和评分项数量另计。 |

规则状态为 `queued`（排队或准备全文及表格）、`checking`（逐规则核验）、`synthesizing`（进入综合阶段）、`completed`（已核定）或 `failed`（本次未核定，含取消、中断和失败）。状态表示核验阶段。已核定的业务结论仍可能为不符、缺项或证据不足。仅有本地提示且 `synthesis_incomplete=true` 的项不计入已核定。

进行中的详情只返回已核定的 `results` 子集和对应的摘要、跨材料矛盾及非合同项，`points` 保留本次完整范围。终态仍提供原有未核定诊断。取消或中断保留已提交结果。结果与版本在同一事务发布，进度接口只读取操作记录中的小型状态摘要。客户端按审核 ID、视图和版本刷新，版本不变时可更新阶段，无须重取完整报告；详情拉取失败时保留已显示版本，忽略过期响应，终态强制核对详情。

进行中，`GET /records?view=audit` 的结论计数与同一进度快照的详情采用相同口径，只统计已核定项。终态保留原有未核定诊断。阶段结果不能送审。每条规则的全部窗口核验并落库后可立即综合。整个任务仍处于 verifying 时，部分规则已可显示 synthesizing 或 completed。两阶段共用模型并发上限。

### 继续完成剩余项

- 在 `POST /audits/:id/resume` 发送空对象 `{}` 和 `Idempotency-Key`。首次返回 202，同键重放返回 200，数据为 `{audit_id,operation_id,idempotent_replay}`。前端打开返回的审核 ID。并发使用不同键时，只有首个成功，后续返回 409。发送任何设置字段或缺少提交键返回 422。
- 仅限当前可访问且未删除的 v4 至 v6 草稿。原提交人须仍有效，正式项目与补件关系须仍可用。共享区其他成员不能代为续跑。送审后即使撤回或退回也不能续跑原尝试。取消、中断、失败或部分完成的任务可补齐缺口，仅有人工确认提示不触发重跑。重启只标记中断，不自动发起计费续跑。
- 详情可给出 `can_resume_in_place`、`resume_block_reason`、`current_attempt_id`、`resume_root_id` 和按时间顺序的 `resume_attempts`。每条含审核与操作 ID、状态、起止时间、剩余规则数、待核表数、删除状态，失败时可含错误提示。历史链接始终打开其原快照，可跳到最新尝试。进度接口不返回尝试列表。
- 继续审核在原快照上生成一次独立记录，保存原材料、合同、规则、项目、阶段与模型配置，不自动送审。会重新核验可用回执。表格评分、比较依据或引文要求变更会使关联检查失效。旧分段事实仍可按原始输入重验，早期 v4 缺少直接原文保证的分段结论须重新综合。局部重跑、新规复审和旧协议报告各自沿用原语义。


### 批量材料审核与补审

- 新审核和复审使用冻结的交付材料、合同及解析版本。先按文件顺序分批读取全部非空正文，长段拆分成多个切片。不同文件可并发核验。ZIP 按已展开成员统计，保留容器供下载。合同只作履约依据。核验范围限于解析得到的文字，解析异常和人工待核项单独提示。
- 进度、记录和 AI 任务分别用 `coverage_state` 表示分段事实核验、`rule_review_state` 表示逐条原文比对。报告详情的 `coverage` 含 `state,reviewed_segments,total_segments,reviewed_files,total_files,files,rule_review`。文件明细含 `id,name,contract,status,reviewed_segments,total_segments,pending_ranges,message`。文件状态为 `pending|complete|incomplete|manual`，未审段号按每份快照的非空段从 1 起计，连续段合并为字符串范围。任务尚未统计或历史无记录时可省略计数。
- `stage=reading` 表示分段核验。模型读取时，网关需按 `batch_id` 和切片编号逐条返回摘要及同切片内可定位的原文。v5、v6 保留可独立校验的有效行，只补缺失或不合法的行。无法确定归属时整批待核。旧协议按整批验收。只对失败部分按原模型的 `max_retries` 预算重试，网关重试与回执校验重试共用预算。长段需所有切片齐全才计一段。每批按上下文、输出上限和表格开销规划，最多 40 片。已校验的旧大批次完整复用，自动重试后仍失败会显示涉及的段号范围和诊断。漏段时不进入逐点判定，任务为部分完成或失败，不可送审。解析警告仍走原有人工复核流程。
- 引文优先逐字匹配。若仅排版空格存在差异，系统仅在该切片内能够唯一定位时回取原文和实际起止位置。汉字相邻的横向空格允许省略，其他连续排版空格可合并，数字或字母之间的分隔不可消失。换行、制表符、标点及文字不作替换。
- `coverage.state` 为 `running|complete|incomplete|legacy`。逐段核验完成后再执行规则检查。只有文件无缺口、所有段落核验完成、全部审核点都有有效结果时，整体进度才到 100%。局部重跑也检查合并后的未完成点。无法判定但已有有效证据的 `doubt` 计为已处理。历史任务保留原状态和结果，缺少分段记录时 `coverage_state=legacy`，缺少逐条原文比对记录时 `rule_review_state=legacy`。两者任一为旧版均不返回旧百分比。
- 新任务统一执行下述原文核验与跨材料综合。每个审核点均须覆盖全部可读原片，分组时逐组记录。v5、v6 区分本地核对与模型核对。局部重跑统计完整底稿，未选点的回执须按当前窗口和指纹复验，重跑点不沿用旧判定充数。
- 旧版逐点报告保留原始语义。旧任务以 `review_facts` 和 `evidence` 对照原文，`local_points` 单计本地规则。历史局部重跑沿用冻结的核验协议，避免在一个底稿中混用两种回执。整批复审使用现行协议。已有版本的全文补审沿用原协议覆盖全部审核点。
- 新任务的 `checked_batches` 统计已校验的审核点与窗口组合，含有效复用。局部重跑未完成点会复用已验证的批次。缺少综合结果时仅补综合。主动选择已完成点重跑会重新比对该点所有窗口。表格存在执行缺口时，新报告需先补审表格与全文。
- 完成局部自检后，若 `auto_submit=false`、全文与逐条核验均完整，且冻结底稿包含比本次重跑更多的点，`GET /audits/:id` 返回 `can_combine=true`。此时加 `?view=combined` 以只读方式返回全量 `points,results,summary,cross_findings,non_contract_items`，标记 `combined=true` 和本次重跑的 `rerun_point_ids`。未重跑点来自本报告已冻结的底稿。其他报告保持默认返回。仅影响查看，不改变重跑、进度、审批或存储的快照。
- `GET /audits/:id/snapshots/:file_id/text` 仅为当前页该快照已核验的段增加 `review_parts:[{start,end,summary,quote,point_checks?}]`，起止为段内切片的 Unicode 码点偏移，左闭右开。每片的 `point_checks` 含 `{point_id,code,title,status}`，状态为支持 `support`、冲突 `conflict`、待核 `uncertain`、无关 `unrelated`、本地判定 `local` 或待处理 `pending`。切片与审核点的关系只作追溯，整条结论以结果为准。旧版缺此字段。资料库解析和原报告不被修改。内部核验缓存和压缩的判定记录不随整份报告返回。
- `POST /audits/:id/retry` 传 `{"resume_full_text":true,"auto_submit":false}`。v4、v5 与 /resume 共享当前尝试、本人及审批历史检查。旧版沿用原工作区权限、项目、阶段、模型快照及全部审核点，校验后复用有效批次，补齐漏段并验证全部审核点的回执及综合结果。旧报告无记录时从头核验。生成新的自检子报告，禁止指定项目、部分审核点或自动送审。旧版摘要报告及未补齐正文的报告普通局部重跑均返回 409。原快照缺失的内容须修复解析后从资料库重新审核。

### 表格结构、分项复算与评分佐证

沿用原有 REST v1 和权限。没有新路由、表或 DDL。`locator_meta.table` 详见 [解析协议](parser-protocol.md)。材料正文、审核快照和单文档版本正文在分页前从同一解析版本补充 `origins`，不会用当前资料库版本替换快照。

- 批量审核及复审会处理有原生行列的多列表。v5 用 `table_review.score_mode=arithmetic|evidence` 区分分值复算和附加佐证核对。表格逐张建图，经校验的明确计分结构或符合模板的非计分巡检表可本地识别。其他表沿用 `table_map`，长表按完整原始行分批。各批只核对本批负责的行，额外提供开头行和所需合并起点。`kind` 取 `score/ledger/checklist/form/other/uncertain`。核验批次、表头、分组和实得行的顺序、唯一性与范围。所有独立数值和公式列须能在映射或 `other_numeric_columns` 中核对。多批列定义不一致、整列漏报、漏项、越界、同一得分重复计入、合计占用明细位置均不能记满。合同约定不能作为实得分。
- 当 `table_map` 提供 `symbol_columns` 时，`legends` 应为每个 `column/symbol` 返回同列表头的 `row/quote`，图例不明确用 0 和空串。必须能从该表该列的表头唯一截取原文，不能夹带相邻符号或借用另一列。正文核验和评分佐证会收到行级 `symbols`，不明确时有 `symbol_pending`。图例行或含义未定的符号行不能单独证明得分有依据。
- 报告各表可带 `symbols`。每组包含 `column/symbol/rows`、起点示例 `example` 和可空的 `legend` 图例引文。按原始格子起点计数，不把表头内嵌的图例计入。缺失、错列、冲突和编造的图例使整表待核，保留已定位的独立符号行号。长表要求各批定义一致。图例和作答均指向原有版本。
- 程序只从冻结单元格读取数值。`sum` 累加原始实得，`weighted` 按实得除以上限再乘百分制权重，权重合计须为 100。另可核对档位、明确扣分、合并小计、总分和可验证的同表 SUM 引用。分数、行号与引用不接受模型代填。独立选择与唯一反推分别标为 `selected` 和 `derived`，同分无选择、公式无缓存或结构歧义均须复核。
- v5 的 `arithmetic` 校验分值、档位、合计及可验证的公式引用，跳过逐项履约佐证。原表有疑点仍须处理。选中 R-E03 或其他要求核实评分事实的规则、适用合同要求时使用 `evidence`。续跑按冻结的完整选择确定模式，两种模式不互用评分回执。
- 佐证模式及原协议的 `score_review` 以计分条件、同排文字与非评分表原文逐项对照。要求每批每项一次，`support/conflict` 必须引用本批独立交付原文，合同或其他已识别的评分表不可单独证明履约。多批有关联时调用 `score_synthesis`，只接受同一项已有来源，有冲突须保留支持与冲突引文。没有独立依据会给出存疑结论。语义识别和证据充分性仍需人核实。系统只能验证映射、位置、数值和回执。
- `GET /audits/{id}` 可返回 `table_review`，含 `state/tables/total_items/total_items_known/reviewed_items/pending_tables/differences/doubts`。各表含 `file_id/parse_version_id/id/name/position/rows/state/kind/headers/reason`，按需返回 `columns/other_numeric_columns/calculation/items/totals/computed/differences/pending/legacy`。分项含 `row/cell/item/actual/limit/citations`，以及可选分组、上限短语、档位、等级来源、权重、扣分、`judgment/reason`。综合时保留 `observations` 分批判断，`evidence_refs` 是从 1 开始、指向本项 `citations` 的序号。单批失败或综合失败时仍保留可验证的原判断，不能据此补出最终结论。引用带原版位置，`cell` 以 `R行C列` 表示。`totals` 列出原填、复算及可检查的公式范围是否一致。`summary.score_differences` 和 `score_doubts` 分别计差异处数和佐证冲突或存疑的项数，均会触发人工复核。经理审批清单包含相应差异、疑点和未核项。
- `total_items_known=false` 时只显示已核数和待核表数。行已定位但分值、档位或引文不能确认时，保留 `pending=true` 和 `reason`，计入已知分母，不计入已核或有佐证。未知结构、待核表、待核行和按所选规则需要但未完整核对的佐证均阻止批量报告手动及自动送审。历史报告无此字段且有待核表时保守隐藏分母。
- 进度、任务和记录按需返回 `table_state`（`running/complete/pending`）。当前阶段可为 `table_mapping/table_evidence/table_synthesis/table_review`，`table_done/table_total` 在前三个阶段计批，汇总阶段计项。执行缺口使整体覆盖不完整，进度不满、禁止自动送审。实质性差异与已核完的证据存疑允许任务完成，仍须处理问题。保留已有送审权限及自检限制。
- 续跑沿用原解析版本并重新校验回执。模型设置、批次输入、原文位置、版本和提示词共同绑定缓存。原件新规复审仅复用校验过且模式一致的表格结构，按新选择确定是否重新判断评分依据。`table_checks` 仅存在内部检查点。旧报告保持原样，复用缺少位置的旧表格重新审核会提示重解析。历史初筛没有执行表格计分和独立佐证流程。
- 单文档审核在 `report.table_review` 返回 `scope=document`，仅核对表内信息，不返回跨材料已核数。计分差异进入 `findings`，无法核实的表进入 `warnings`，阻止直接得出通过结论。正文引文仍只从 `document` 校验，`tables` 为解释位置的上下文。

### 原文核验与跨材料综合

- 新增 `POST /audits`、补件及整批复审无需强度参数。流程版本由服务端写入审核快照，客户端无法降级。提交、进度、送审和审批路由沿用现有接口。新报告通过 `coverage.rule_review.synthesis_state` 识别综合进度。任务和记录使用顶层 `synthesis_state`。
- v2 至 v4 的全部原文由模型逐片或逐组核对，`local_points=0`。v5、v6 见下文。程序另行核对合同依据、明确排除范围、必交文件、日期顺序、工单冲突与原件识读情况。明确规则结果优先，`method=rule` 仍须取得全套核验回执。若回执完整但综合失败，已确定的规则问题可保留并标注 `synthesis_incomplete=true`，不计综合完成。核验回执或综合有缺口时禁止送审。
- `stage=reading` 按分段协议核验原文，`coverage.state` 与进度的 `coverage_state` 反映文件及段落覆盖。v5、v6 有部分有效回执时可继续独立审核点，漏段阻止依赖点完成并拦截整批送审。旧协议漏段阻断后续阶段。解析不完整、人工待核等缺口单独展示。

#### v5 十组共享审核

- 继续使用冻结的 `points[]` 与 `selections[].point_ids`。可返回 `review_group` 和核对过版本的 `execution_guidance`。服务端按编号、标题、标准、取证要求和合同约束校验适用性。同号改版、未知规则和合同覆盖条款保留完整原规则核验。显示分组本身不授权简化。
- 同一快照按原顺序建立一份全文索引，完整可读的结构化材料可在本地逐片绑定引文、勾选顺序及原始位置。回执标记 `reading_method=local`。模型和本地回执都必须通过位置、覆盖和归属校验。进度 `local_units` 指本地核对的原片数。
- 每条规则保留独立回执和引文。明确无关的材料可由服务端标为无关。相关原文能完整装入时可直接参与该点综合，其余按原文窗口核验。仅有本地相关性记录不能当作综合结论。未读片段、缺少回执、综合容量不足和未核反例仍拦截送审。
- `coverage.rule_review.local_pairs` 与 `ai_pairs` 分别统计本地和模型核对的有效组合，合计等于 `checked_pairs`，分母按原片或证据组乘审核点数。`local_points` 只计回执完整且本地已有最终结论的点。进度、列表及任务可返回 `local_units,local_pairs,ai_pairs`。
- `results[]` 可带 `review_group`、`check_method=local|hybrid|ai`、`file_checks:[{file_id,verdict,reason}]`。仅展示有独立依据的交付文件。模型填本次已核引文的序号，由服务端换回文件标识。合同、纯范围锚点不能生成交付结论。缺失表示无单独判定。整批通过与文件负面结论冲突时转待核。
- 一次读取返回部分有效行时保留原编号。补核请求使用临时连续编号，经校验还原到原行。读取期间收到 HTTP 402 停止后续调用，已核原片可保留为部分进展。缺口不能计为完成，续跑不自动送审。旧快照不升级。详见[本地验收](十组共享审核-20261222.md)。

#### v6 全文核验与局部补核

- 新任务默认冻结 `review_version=6`，沿用 v5 的十组、表格及快照字段。可定位的原生正文按片绑定原文和勾选状态。同批无法可靠定位的部分按原文交给模型。整篇能容纳时逐点附原文综合，大材料仍走分窗和分段。通用和自定义规则的明确本地问题保留，仍要完成独立语义核验。文件间对账限本批，区分实际执行、工单、出具、签署与汇总。
- 位置、数量、符号和清单一致且全部明确未勾选的片段允许省略全零选项串。服务端从原件回填并校验。未知、冲突、混合、漏框、漏引文不能套用。业务要求必选却未选仍须记录缺项或疑点。
- 新建 v6 分组任务由服务端冻结 `group_labels=true`。此字段仅在内部快照使用。模型只须照抄本次短编号和原片标签，例如 `{"batch_id":"原值","results":[{"point_ref":"r1","checks":{"A":"N","B1":"S","B3":"C","C2":"U"},"reason":"核对理由"}]}`。每组二选一，组名只可标 N 明确无关，原片只可标 S 支撑、U 待核、C 冲突。每点覆盖全部应核组，相关组未单列的原片保留为组内上下文，不推定无关。
- 先验批次号，再按本批映射还原审核点。乱序可还原，混用两种点编号、越组、未知标签、多余字段或重复键均不能作为有效回执。兼容整批使用原 `point_id` 及经验证的嵌套分类。旧数组仅适用完整窗口，只有全部组已有归属时允许补空无关数组。无短编号标志的 v6 续核沿用原协议。外部 API 仍使用原审核点 ID。
- 重试只发未完成点所缺组的并集，`only_groups` 限定每点范围。越组或归属不清时重核受影响点。重新绑定批次号，完整校验后落库。日志事件 `audit.group_validation` 记录错误分类、修复量和待核组合数，不记原文。v6 遇 401、403、402 停止后续调用。
- 新短编号批次的非流式 HTTP 200 若在读取正文时超时，尚有多个待核点和重试余量时返回过程标记 `next=split_points`。和输出截断一样，丢弃不完整回复，按原始点 ID 继承此前已核实的组，最多拆两层、每层消耗各点一次重试。子批次串行执行，可能重复传输共用原文并增加总请求数。任务取消、总时限到达、未收到响应头及普通连接错误不触发此分拆。
- 同一请求内相同表格可通过 `headers_from` 指向完整表头。补核重新计算表头引用。表格与跨文件对照的综合请求过大时，可将该行的批次、段内起点与原位置并列放在 `loc`，保留 `unit`、文件、合同身份、单元格和选项。校验按未压缩原片执行。仍超限则明确未完成。
- 缺原文（包括整份材料或合同 0 段）、必审回执、表格技术核验或逐点综合时禁止手动和自动送审。可读原文已核、只剩流程允许的人工提示时，可按权限显式送审，经理端保留复核项。v6 自动送审须整单完成。详见[开发与验证记录](审核引擎优化-20261223.md)。

#### v6 新审核的最终综合与表格状态（LAYER-1223）

- 服务端为新建的默认 v6 审核和重新选规则发起的整批复审冻结 `layered_synthesis=true`。此标记不作为客户端入参。原报告续核、局部重跑和历史检查点沿用原标记。无该标记的快照继续执行旧协议。补审按原模型、原规则和原解析版本核验。
- 适用范围仍为同一批。四条通用必审，专项按原选择，合同与审批要求保留。每点须收齐各组回执。直接综合须带上全部相关原片、同组上下文、分歧和范围对照。重复表头仅在同一物理表且内容相同时共享。压紧传输格式后仍按原始位置、数值、否定词、复选框与单元格校验引文。范围说明可以解释分段对照，不能代替交付记录、第二份独立交付或合同条款。
- 先用配置窗口。仅官方 DeepSeek Flash 的非流式新审核，配置窗口介于 65,536（含）和 131,072（不含），且完整证据按原预算容纳不了时，允许**最终综合单次请求**使用 131,072 token 的本地估算窗口。输出上限、超时、并发、重试、思考方式、其他阶段和持久配置不变。容量按序列化字符数预估，实际用量看网关回报。超过上限先分段，必要原文再装不下则未完成，不截断或默认为通过。
- 输入 `synthesis_protocol=3` 允许使用紧凑明细。每行含本次引文编号、原文、标记、位置数组、可选表格和可选原片属性。位置含全局原片号、文件、批次、起点和原件定位。表格含同文件 `table_defs` 引用、物理行、单元格和可选行属性。单元格的第 4、5 项如有则为合并终点。明确同一行的起点后只内联终点，跨行来源仍保留自身坐标。模型只返回本次 `index`，校验不使用缩写替代原件。
- 分段 `facts_by_slot=true` 时，`checks` 逐个覆盖本次局部序号。C 冲突、U 待核、K 关键、R 其余已核。每个 C、U、K 在 `facts` 中有一项独立非空说明，单项仍限 300 字。缺项按原重试预算补缺口，重新绑定局部编号，收齐后才保存整段。旧式完整全局编号数组仍按原八字段和整段 300 字检查。各段事实通过全局原片号回查，终审不得直接依据摘要判定。
- 合同组数和原文字数都占过半、非流式、并发至少 2 时，按实际待审点负载在现有上限内预分 2 至 4 批。仅拆审核点，保留整个窗口、原有重试次数和取消控制。只剩一个审核点发生输出截断时，要求模型简述后再核。未收到响应头仍遵循原网关错误处理，401、403、402 仍停止后续调度。
- 原件复选框清单不改。核验覆盖可扣除已定位的文字图例，保留原符号、坐标和解释。手动确认、图像、含义不清或与真实选项混用的符号均不按图例排除。空框是未勾选状态，是否构成缺项由规则判断。评分档位须与表头唯一匹配，支持勾选在文字前或后。共用跨行跨列勾选、重复、多选或不明档位留待核实，独立算术结果保留。
- 进度和详情可选 `synthesis_steps_done`、`synthesis_steps_total`、`synthesis_planned_points`，分别表示本次已核实的综合步骤、当前已规划的步骤和已纳入规划的规则数。规划总数可以增长。原片与组数分别统计。只有 `synthesized_points` 计入最终规则结论。分段走完或表格待核各自显示，不能把它们相互推断。
- 逐点可返回 `synthesis_protocol=3`、`synthesis_context_window`、`synthesis_units` 和 `synthesis_direct_units`。前置失败可无容量字段。诊断包括 `layered_evidence_incomplete`、`layered_context_too_small`、`layered_final_invalid`，保留 `quote_mismatch` 等明确原因。本地已有确定发现但综合未完成时保留业务结论，行上 `synthesis_incomplete=true`，技术原因看 `synthesis_section_error`。摘要可附 `synthesis_incomplete=true` 和 `manual_review_required=true`，业务计数不重复。待核与技术未完成分别展示，送审仍以服务端完整性与权限校验为准。详见[分层综合核验记录](分层综合核验-20261223.md)。

#### 同批原文、合同定位和逐点综合（SHARE-1223）

- 仅新建的默认分层 v6 和重新选规则发起的整批复审可启用。服务端冻结内部版本。续核和局部重跑沿用原报告的模型、协议、材料解析版本与规则。客户端不能指定或切换内部版本。无需迁表。
- 审核进度、任务与操作记录可以返回 `shared_evidence`，详情及合并视图位于 `coverage.rule_review.shared_evidence`。缺少对象表示本轮未采用，不能解释成零覆盖。前四项是全批原文的数量，最后一项是本次计划。各值为非负整数。

| 字段 | 口径 |
| --- | --- |
| `contract_units` | 当前合同原片数。同一片可供不同规则独立核对。 |
| `reused_contract_units` | 本次命中已有合同位置索引的原片数，上限为 `contract_units`。冷启动通常为 0。 |
| `delivery_units` | 当前交付件的原片数。 |
| `fact_count` | 原文中定位的线索数。同一句可命中多类，不能据此计算履约次数。 |
| `direct_points` | 本次重新校验历史结果后，尚待整批通读的规则数。续核只计未完成且符合条件的点，局部重跑只计本轮选择。不得计入已核进度。 |

- 原文字段、图例、肯否定、编号、频次等线索只用于定位。每次先重新检查全文、文件身份、表格和选项。合同索引限定工作区、文件与内容、解析和修订版本、原文位置、表格及控件解释。进程只缓存至多 8 份合同的类别和偏移，不保存原文、模型回执、交付件或规则结论。跨文件比对只在当前批次发生。
- 全部原片均适用、表格和阅读无缺口、输入与输出均有余量时，可逐点发 `task=strict_synthesis` 的完整原文。模型请求有 `shared_evidence_version=1`。同一原文在各点中使用相同编号，`evidence` 逐行保留全文，`source_ranges` 绑定文件、批次及表定义，`table_defs` 保留物理表与单元格定位。按 `group_ranges` 与 `batch_ranges` 校验。可选 `fact_index` 和 `fact_spans` 仅作定位，后者以原片内从 0 起左闭右开的字符范围记录。不能以线索代替原文。存在需要对齐比较的同模板文件时保留先分类再综合。
- 回复除标准综合字段外，须给出 `group_checks` 和 `batch_notes`。组号从 1 起，恰好一次，整组无关才用 N，否则给出该组内原片编号及 S 支撑、C 冲突或 U 疑点。说明按批次有序逐项给出。每点分别校验规则、回执、批次、原文与引用，缺组和缺结论均不能计为已完成。有相关交付组须引用相关交付原文。全不相关时补充范围说明。通过或不适用须核实相关批次、冲突和疑点，不能排除时保留待核。
- 完整回执和结论一起记入进度。已定位的反例和疑点在本点同一输入的重试及续核中保留，但不计为完成。流式预留思考和重试空间。完整请求耗尽原重试额度且最终被截断时，保留未完成状态，用户再次续核时该点回到分窗核验后综合。待核保留人工复核提醒。送审权限、技术缺口及人工复核门槛不变。
- 新审核的服务端快照另存 `inspection_clock_check`，与共享协议同时生效，不向客户端开放或下发。既有任务缺少此标记时，续核不新增时间判断。仅内置、判定标准未改的时间链检查同一巡检记录中同段、同日、含时分且有明确字段的巡检与到场时间。排除场次或身份不明、自动采集、远程、示例及有歧义的日期。巡检时间在前时保留两项原文位置，作人工待核提示（`inspection_clock_order`），不直接判为违约，不替代其他判定。与更强问题并存时保留其诊断与时间详情。分窗失败或停用续核仍未完成，保留提示、引用及 `synthesis_review_required`。
- 过长、证据不齐或不满足原片还原校验的请求沿用分窗、分段和既有取证要求。协议细节与实际验证见 [合同复用与共享事实核验](合同复用与共享事实-20261224.md)。

#### 证据分组与兼容

- 普通新审核、补件与整批复审由服务端冻结协议。默认 v6，设置 `AUDIT_REVIEW_VERSION=5` 后仅新建任务回到 v5。旧版 `4` 保持原证据索引协议，旧版 `2` 与兼容自检保持逐片核验，旧版 `3` 保持原分组协议。续跑沿用各自快照，不能由客户端指定协议。无需增加提交字段或修改数据表，送审权限不变。
- v4、v5 继续使用下述 v3 的分组、校验和断点规则。新建任务按原并发上限轮转调度独立阅读批次。仅在同工作区、同项目、同阶段、同模型设置、同一组材料和合同解析快照、直接父报告的全文、选项与表格检查完整，且仅变更规则集合的整批复审中，才可重验上次阅读回执。校验包含原始请求、引文、位置、摘要和选项。校验失败的批次重新读，规则核验和综合判断全部重新执行。
- `GET /api/audits/:id` 及其合并视图可返回 `evidence_index={version:1,source_units,source_files,rules,families}`。仅在有效的规则核验阶段结束后生成。原片数包含长段切片，文件数包含有原片的交付及合同。旧报告、未到该阶段或无法识别的版本不提供这些统计。客户端仍按 `points` 与 `rule_versions` 还原当次规则，不向现行规则库补查。
- `rules[]` 按当前视图的审核点顺序输出 `point_id,checked_units,related_units,conflict_units,uncertain_units`。按已验回执还原原片，相关数含同组上下文，冲突与疑点只计直接标记。普通局部重跑只返回本轮点，合并视图按合并点集返回。计数不能代替覆盖状态、综合完成状态或审批条件。
- `families[]` 为 `{file_refs,shared_units,variant_units}`。`file_refs` 从 1 开始引用同一报告的 `materials` 顺序，不包含合同。两个计数为全组各文件相同、差异位置的原片之和。每个原片仍有各自的文件、位置和回执。原始索引、缓存、关联矩阵和校验标记不回传。
- v4、v5 内部综合输入的 `comparisons` 逐组给出文件序号及按文件排列的全局原片号。仅用于范围的原片继续标记 `scope_only`。未核清表格标记 `table_pending`，仅以待核表为交付依据时保留引文并转为疑点。普通表单或台账的完全相同表头可在同一请求、同文件同表内用 `headers_from` 引用，阅读时按批内 `index`，综合时按全局 `unit`。
- 无法分组时，v4、v5 也须带齐相关原文或逐段核对。纯文本超过预算可将定位元数据转为与证据逐项对应的 `origins`，合同属性取自校验过的文件清单。各分段已完整核验后若最终仍超限，可对同份交付内逐字相同的长尾原文共用 `shared_endings`。每片前缀、疑点、反例及引文锚点独立，服务端始终按未压缩原片校验。再超限保持未完成。
- v3 至 v5 在源文件可读、有相邻结构时启用分组规划。逐段读取仍需每片自己的摘要、引文和原顺序选项。结构化文件每批按正文 5,000 个码点、32 片和模型输入输出预算取限，超长单片另受原有硬限制。待人工复核的文件、无法可靠成组、单片成组无收益或窗口超预算时，规则核验沿用下述逐片协议。任务不混用两种回执。分组中的缺项不能用逐片推测或默认无关补齐。
- 分组窗口沿用 `task=strict_review`，增加 `review_unit="group",first_group,groups`。每组为 `{group,file,first,last,headers?,context?}`，组内最多 12 片、1,800 个正文码点，窗口最多 16 组，每批最多 12 个审核点。组和原片在该窗口内分别从 1 编号，first 与 last 含端点。原片保留正文、定位、表格及选项信息，不跨文件合组，不跨物理表合并表格行。每个 units 元素携带本批 group 和原片 index。checkbox_count 仅出现在逐片阅读请求中。长表各组共享表前说明及可用表头。映射未确认时可按原网格提供物理列、表起始行，候选表头标为 unverified_headers。坐标失效时只给原文定位提示。这些上下文不增加覆盖数，也不能单独作为引文。
- 返回 `{batch_id,results:[{point_id,unrelated:[组号],evidence:[{group,support:[原片号],conflict:[原片号],uncertain:[原片号]}],reason}]}`。每点的每个组号在两个数组中必须恰好出现一次。相关组至少一处组内原片证据，空分类可省略。同组可有多类，不允许跨组引用、重复片号、区间、默认值或缺理由。组状态按冲突、待核、支持、无关排序。已核验的 `review_parts[].point_checks[]` 增加 `review_unit="group",group`，group 是全局从 1 起的组号。status 表示所在组，cited 仅指这一片是否直接入选本批证据。直接引用的原片可带 citation_class，取 support、conflict 或 uncertain，不能以整组的 status 替代该值。待处理的原片可能尚无组号。
- `coverage.rule_review`、进度、列表和记录增加可选 `review_unit="group",total_groups`。`total_units` 仍为实际切片数，`total_segments` 仍为原解析段数。分组时 `total_pairs=total_groups×total_points`，`checked_pairs` 统计有效点组回执，按组号和原片范围逐窗复核。分组规划尚未完成时为 group、total_groups=0、total_pairs=0，阅读失败也保持待统计。规划确定回退时改为 unit。两种路径均在 audit.verification_plan 记录原因和数量，不记录原文。旧版不含粒度或值为 `unit` 时沿用逐片口径。未知粒度或组数与总数不符不能显示已完成。
- 在原重试预算内，仅剩一个审核点且其他组归属明确时，缺失或重复的组可单独重排编号补核，映射回原窗口且完整校验后才落库。越组引用、格式或归属不明时重核完整失败点。输出截断时可将未完成的多点请求二分，最多两层，按原并发上限串行处理子批。无剩余重试次数时保留未完成。
- 证据可完整附入时直接综合。分组审核单次无法装入全部相关原文时，按原序、尽量按组拆分 `task=strict_synthesis_section`。每段只提交完整原片，保留全局 `unit`。v4、v5 可另发本次请求内连续的 `slot`。此时返回 `review_id,point_id,section,facts,checks`，checks 按 slot 字符串编号逐一标记 K 关键、C 冲突、U 疑点或 R 其他已核。仅漏号且归属明确时，可在原重试次数内单独提交缺失原片并重新编号，所有原片回执齐全后才保存。兼容 `review_id,point_id,section,checked_units,facts,key_units,conflict_units,uncertain_units`。逐个回传全部原片号，后三类引用互斥且合计至少一处。各段只报告事实，不能独立判定。已校验的段按模型、提示、审核点、原文及位置绑定，失败后续跑可复用。内部 `section_checks` 不向报告返回。
- 最终 `strict_synthesis` 含全部批次意见、`section_findings` 及直接证据。各段的关键证据、新旧冲突和疑点、直接引用的合同条款、范围锚点以及每个相关文件至少一处原文都必须附入。各段均有回执时 `omitted_related=0`，分段已核但最终未直接附入的数量另记为 `indirect_units`。只凭各段摘要不能作结论。存在间接证据时判缺项仍须解释 `missing_basis`。判通过或不适用须引用每段原文，逐项引用并解释全部冲突、疑点。引用缺段或疑点未消除时转待核，冲突未说明时拒收。旧报告的 `omitted_related` 缺口仍按原有条件阻止自动送审。
- `results[]` 可选字段 `synthesis_sections,synthesis_sections_done,synthesis_units,synthesis_direct_units` 依次为计划段数、通过校验的段数、原片总数、最终直接附入数。`synthesis_review_required` 表示需人工核对，阻止自动送审。分段回执错误、单片放不下、最终关键证据仍超限对应 `section_receipt_invalid,section_context_too_small,section_final_too_large`。这三种情况不记综合完成，不可送审。原有表格、复选框、审批权限和旧自检限制保留。
- v3 至 v5 仅在同一执行、工作区、模型参数、网关和阶段下，收到可能由 JSON 模式引起的 400，紧接着去除该参数且取得通过业务校验的完整 JSON 时，后续批次才复用兼容方式。若明确拒绝其他参数或命中上下文、权限等限制，则不做此探测。运行日志以 `json_mode_reused` 标明。HTTP 402 记录 `payment_required` 并停止同一执行的后续模型派发，已在途的请求仍可完成。队列停止取新任务，不再逐一写入未派发批次。有效回执保留，缺口按原流程补审。重新执行时清空这两种临时状态。
- v2 至 v5 连续中断补审时，尚未进入规则核验的占位结果不覆盖已完成的综合候选。v3 至 v5 表格核验进行中保留后续阶段尚未访问的候选回执，完成时只留下本轮校验通过的记录。所有复用均须匹配冻结输入和原协议，候选不计入进度。

#### 逐片协议与通用综合要求

- `stage=verifying` 顺序划分原文窗口，结合模型上下文和输出上限，每个请求最多 64 个完整切片、12 个审核点。受模型并发上限控制。模型输入 `task=strict_review,batch_id,batch,first_unit,files,units,unit_count,points`，`files` 为 `{ref,name,contract}`，`units` 为 `{index,file,position,text}`。index 从 1 起，file 对应 ref，text 是完整切片。每点必须覆盖同一组全部原文窗口，无检索裁剪。批号绑定提示词、规则集合、位置、输入及模型参数。
- 回传 `{batch_id,results:[{point_id,segment_checks:{support:[],conflict:[],uncertain:[],unrelated:[]},reason,citations:[{index}]}]}`。同名 JSON 字段、错批、错点、点重复、切片重号、漏号、缺尾、越界、区间、默认补齐均拒收。每点四组整数须互斥且并集为 1 至 unit_count，允许所有编号属于同一分类。须给本批说明，有相关切片时至少引用一条有效关键证据。只引用本批非无关片，不得重复，附引文须能定位。批内引用指向完整切片，综合时重新编号。
- `stage=synthesizing` 对核验回执齐全的各点独立请求 `task=strict_synthesis`，含 `review_id,point_id,point,file_inventory,batch_findings,evidence,omitted_related`。原判仅作对照。提供所有批次意见及对应的引文编号、每条关键引文及冲突的原文、各相关文件至少一片原文。证据按 index 引用，按 unit 还原原始顺序，start 为段内码点偏移。不依据单批未见、票数或关键词直接作业务判定。无相关交付片段时，每份交付件的范围原文标记 `scope_only`，不能据此判通过或不符。
- 逐片核验的必要证据超出上下文时该点未完成。其余相关原文按估算可用空间追加。因容量未附的相关切片数 `omitted_related` 大于零时在结论详情注明，判缺项另须说明直接依据及未附部分的影响 `missing_basis`。返回 `review_id,point_id,verdict,reason,reason_detail,suggestion,citations`，校验引文、独立来源、合同依据及冲突排除，沿用下文分歧项综合复核约束。待核、缺项、不适用等有效结论均计为已综合。
- 详情的 `coverage.rule_review` 和进度、任务、记录均含 `total_points,checked_pairs,total_pairs,synthesized_points,synthesis_state`。逐片协议的总回执数为点数乘以可读切片数，分组口径见上节。`completed_points` 单计已取得全套核验回执的点，`rule_review_state` 与详情中 `rule_review.state` 表示规则核验阶段，`synthesis_state` 表示综合阶段，取 `running|complete|incomplete`。规则回执齐全时仍可能存在综合缺口。即使所有点已处理，也必须三阶段均完整、无解析缺口并且任务已完成才会返回 100%。回执能核查输入、输出及证据位置，不能证明模型理解或结论准确。
- 快照正文的 `review_parts[].point_checks[]` 中，已核对的每个组合均可查 `status,batch,batch_id,reason,cited`。reason 为该审核点在本批的说明，cited 为该切片是否入选本批关键证据。未处理位置为 pending。存储的分类序列只来自逐个编号的有效回执。
- 模型网关重试与校验共享原模型预算。整批无法归属时重试该批，个别点缺失或异常时先保存有效点，仅重发受影响点与对应原文窗口。取消、中断、失败后由用户明确续跑，校验冻结原文、位置、提示词、模型、规则与已保存回执，未落库的在途请求须重发。综合复用还校验整套批次、综合提示词与原结果摘要指纹。内部检查点不随报告返回。全部基于既有快照 JSON，无数据库结构变更。

### 旧版任务与幂等兼容

- 旧版 `fast_full_text=true` 已停止新建及续跑，返回 422。此前已受理的原始请求重复提交同一幂等键和请求体仍返回原任务。升级前入队的初筛仍可按原快照完成。历史 `coverage.rule_review.state=screening`，`point_checks` 可含 `screening=true`。区间标签不算逐片回执，无完成百分比。
- 旧客户端传 `strict_full_text=true,auto_submit=false` 新建时仍使用版本 2 的逐片核验流程，并保留原独立自检的送审限制。缺省、显式 false 或更换模型均不能关闭全文比对。历史自检和初筛不会因升级而取得送审权限。
- 历史独立自检未完成或历史初筛需重新审核时，详情可返回 `can_strict_review=true`。页面仅展示一个继续或重新审核操作，使用 `POST /audits/:id/retry` 和 `{"resume_full_text":true,"auto_submit":false}`。兼容旧版自检续跑参数，禁止指定额外审核点、项目和自动送审。保留原报告、证据、已有判断及原送审限制。
- 旧初筛从原文重新核对，不复用区间分类。历史原判通过 `original_result` 供对照。旧报告与冻结材料不回写。
- 历史初筛详情中，一个审核点若有至少两片且全部分类相同，返回该项的 `uniform_check`（与 `point_checks.status` 的四种模型分类一致）。前端按此字段提示并筛选，便于核对原文。不更改结论、进度或存储快照。

### 旧版分歧项综合复核

- 仅当原自检全部可读正文、逐点切片均已核验，且存在 `diagnostic_code=batch_disagreement` 时，报告 GET 带 `can_reconcile=true` 与 `disagreement_count`。局部重跑按冻结的完整底稿与本次结果计算。综合复核中断或有失败项也可仅续跑未完成项。
- `POST /audits/:id/retry` 带 `Idempotency-Key` 和 `{"reconcile_disagreements":true,"auto_submit":false}`。沿用工作区、规则、模型、合同、交付材料、阶段和解析快照。不得混用自动送审、全文补审、另选项目或指定审核点。产生新的全量自检报告，源报告与切片判定不变。综合复核报告仅供自检，禁止送审。报告、进度、任务和记录含 `reconcile_disagreements` 标识。
- 每个分歧项独立请求原模型。请求含 `task=reconcile_disagreements`、`review_id`、审核点、原判断与各批意见、原文证据及冲突切片。所有原引文按文件、解析版、段、字符起止位置回查。无法验证或上下文不足时该项未完成，不裁剪原证据。响应须回传 `review_id,point_id` 和有效判定、依据、非空综合说明 `reason_detail`、按需建议、有效原文引用。判通过或不适用时如有冲突，必须逐一引用冲突来源并写 `conflict_resolution` 说明如何排除。保留既有合同依据及跨材料矛盾校验。传输与输出错误沿用原重试上限，失败不计完成。非分歧项及已复核成功项直接沿用，不再调用模型。
- 每个复核项保留 `original_result`，含原判断、说明、建议、诊断码和引文，可在报告中对照定位。新版分歧项还会保留 `batch_findings`，包含每批原判、理由、建议和 `citation_indices`（从 1 起，指向该项原引文）。无批号映射的旧快照沿用已有分批意见与去重引文，不推断每批归属。逐点阶段进度仍按有效审核点统计，原文核验记录不被综合复核覆盖。

批量模型判定为 `fail` 或 `missing` 的跨材料矛盾须有至少两份不同交付材料的有效引文。一个文件多行、改名副本、合同条款均不能充当第二份交付证据。单侧有效引文保留并转为 `doubt`，诊断码为 `insufficient_cross_evidence`，不进入 `cross_findings`。合同范围、非合同项及合同履约不符须同时有交付和合同依据，缺合同引文转为 `doubt`。未给有效引用、编号越界或引文不符仍为 `incomplete`。已生成的历史报告与审批快照不回写。

资料详情的 `readability.manual_review_pages` 返回仍需核对的页码。批量报告的 `summary.manual_review_required` 表示存在需要人工核对的原件，`manual_review_files` 按文件列出 `id`、`name`、`purpose`、`pages` 和 `warnings`。整份文件无法定位到页时，页码数组为空。单文档报告在 `manual_review_pages` 中保留送审时的待核页码，已有可核验的不符项仍可给出 `fail`。

## 操作记录

GET /records 支持 view=audit|all、type=upload|audit|reaudit|retry|reparse|contract_rules|doc_review|change、status、tag_id、version_id、model_id、from、to、q、deleted=true|false。返回 {id,type,title,status,created_at,updated_at,deleted_at,audit_id,parent_audit_id,error_message}。GET /records/:id 追加 files,material_ids,related_audits 及审核类的报告链接 ID。DELETE /records/:id 移入回收站，POST /records/:id/restore 恢复，DELETE /records/:id/purge 仅清理回收站内已结束记录，前端二次确认。排队或运行记录删除返回 409。

审核列表、记录详情和审核详情返回 `can_delete`、`delete_block_reason`、`has_approval`。删除使用操作 ID。服务端按工作区、操作 ID 及审核 ID 核对所有关联审批，包含待指派、审批中或未知状态的任一记录均阻断删除，过期页面提交返回 409。已通过、例外通过、退回、撤回或已替代的批量报告可移入回收站，但只要有审批历史就禁止彻底删除。已送审的单文档记录保留原限制。共享区沿用原有记录管理权限，审批阅读和送审另行校验。

合同规则、角色授权及经理指派记录返回 `retention_reason`，不可删除。批量导入仅为实际变更写入 `import_users` 流水，仅管理员可见。管理员可按 `GET /records?type=change&q=<批次号>` 检索，详情的 `details` 含批次号、表格行号、变更前后角色及部门是否变更。

共享区的资料和修订返回 `uploaded_by` 与 `uploaded_at`。审核、复审和操作流水返回 `actor`。人员快照为 `{id,username,display_name}`。变更流水的详情返回动作和目标信息，历史缺失的人员字段可为空。

## 我的工作台

登录后访问 `GET /workbench`，返回 `todos`（待我处理）、`submissions`（我发起的）和 `projects`（我的项目）。待办的 `action` 为 `confirm`、`decide`、`rectify` 或 `assign`，分别对应确认合同规则、签批报告、退回整改和指派经理。共享工作区按实际经办人归集个人事项。项目关系与待办按当前指派和审批状态计算。

签批待办可带 `submitter_name`，原提交人的退回事项可带 `return_note`（总体意见前 120 字）。补件排队、运行、自检、失败和取消期间保留原整改事项，关联送审成功后只显示新版。
本人发起的单文档审核及其审批可带 `document_id`。前端按项目和文档归组早期失败记录。接口保留每次尝试的记录，不按标题合并。

## 单文档审核历史

`GET /document-center/reviews/:id/text` 和 `GET /document-center/reviews/:id/download` 从指定审核记录冻结的解析版本和原件 SHA-256 读取正文及原件。访问权限和回收站状态与报告详情一致。历史记录缺少对应版本字段时返回 404 及 `snapshot_unavailable`。唯一匹配的引文在 `findings[].locator_label` 中返回所在位置。

## 项目经理审批

普通成员、项目经理、管理员共用原有登录接口和工作区。管理员用 `PUT /admin/users/:id` 的 `role` 字段授予业务经理资格。管理员可在 `GET /approval-admin/projects` 读取待登记项目，在 `GET /approval-admin/managers` 读取在用经理，再通过 `PUT /approval-projects/:id/assignment` 保存 `manager_id`。替换或清空已有绑定时须传 `note` 记录原因。普通成员通过 `GET /approval-projects` 读取正式项目基础名录。

在用项目经理可用同一指派接口将 `manager_id` 设为自己的人员 ID。事务内要求当前工作区、项目 `created_by.id` 与操作者身份相符，且原 `manager_id` 为空。成功后项目成为正式项目，按新指派更新待签批事项并保存操作人。经理代他人登记、指派其他人或清空指派返回 403，已有经理时返回 409。管理员只能指派在用且来源匹配的项目经理，指派管理员本人或其他无效对象返回 422。

批量审核提交时可传 `project_id` 和 `auto_submit`。选择正式项目时默认自动送审。已结束的批量报告和单文档报告可由原提交人通过 `POST /approval-source/:kind/:id` 送审，请求体含 `project_id` 和可选的 `supersedes_id`。来源为 `audit`（报告 ID）或 `document`（审核任务 ID）。同路径 GET 返回 `approval`、`project_id`、`can_submit`。

从原审批补件发起 `POST /audits` 时传 `supersedes_id`（原审批 ID）和原 `project_id`。仅允许本人在同一工作区和正式项目下接替无新版的退回或撤回批量单。普通新审不根据项目自动关联。自动送审时在新审批落库的事务内连接前后版本。仅自检时，报告与原提交人对它的局部重跑保留补件关联，原提交人可从 `GET /approval-source/audit/:id` 读取 `supersedes_id`。手动送审即使省略该字段仍按原关联处理，改绑或并发占用返回 409。原审批详情的 `replacement_pending=true` 表示新版正在处理，暂不允许重送。单文档原提交人可从审批详情的 `document_id` 回到原文档，新版手动送审时显式传原审批 ID。

同一报告快照被退回或撤回后，重送仍归原项目。补件产生的新报告可以关联同项目、同提交人、同来源类型的退回单。退回或撤回的审批单只允许一个后续版本。成功后原单保留原结论，`next_id` 指向后续审批，`can_resubmit` 为 false。并发提交中的后到请求返回 409。已存在的旧链通过后续审批的 `previous_id` 识别。

`GET /approvals` 返回有权查看的审批摘要。详情由 `GET /approvals/:id` 返回，有证据权限的参与者可在其 `/files/:file` 下访问 `text` 和 `download`。项目例外台账为 `GET /approval-projects/:id/exceptions`。管理员的派单清单只含摘要。

`POST /approvals/:id/action` 接受当前 `version`、`action`、`note`，以及可选的 `decisions`、`prior_exceptions`。操作包括 `draft`、`approve`、`return`、`withdraw`。版本或状态冲突返回 409。逐项处置使用报告冻结的 key，核实须说明并引用快照文件，例外须记录原因、阶段，有补件承诺时填写责任人和期限。历史例外使用台账 ID 逐项核销或续批。项目经理签批后，常规报告直接进入 `approved`，含例外放行或续批的报告进入 `approved_with_exception`，同时更新台账，均允许经理自审。可签批的详情提供 `ledger_revision`，例外放行或续批时须回传该值，以检测台账变更并避免旧版页面将请求复核误作最终签批。旧待二审单转回项目经理，保留原意见并等待签批。失败、取消和中断的审核任务不可送审。

## 按文件分批审核、三轨进度与存储容量管理（BATCH-1224）

### 三轨核验覆盖与跨材料初筛扩展字段

在新建默认 v6 共享审核且启用 `AUDIT_FILE_BATCH=1` 时，`GET /api/audits/:id/progress`、`GET /api/audits/:id`（含 `?view=combined` 合并视图）、`GET /api/records` 及 `GET /api/ai-tasks` 以纯增量方式提供以下可选字段。原有字段口径与响应外层结构保持不变。

| 字段 | 出现位置 | 类型与含义 |
| --- | --- | --- |
| `file_batches_done` | 进度、记录、AI 任务顶层及报告 `coverage` | 可选非负整数。按文件分批核验（Stage 1）已完成的文件批数。 |
| `file_batches_total` | 进度、记录、AI 任务顶层及报告 `coverage` | 可选非负整数。按文件分批核验的总文件批数。 |
| `cross_material_state` | 进度、记录、AI 任务顶层及报告 `coverage` | 可选枚举：`pending`、`running`、`complete`、`incomplete`、`not_applicable`。非活跃终态若残留 `running`，读接口统一归一为 `incomplete`。 |
| `coverage.cross_material` | 报告详情 `GET /api/audits/:id`（含合并视图） | 可选对象，包含 `state`、`compared_pairs`、`total_pairs`、`unmatched_files[]`、`bridge_evidence[]`。 |

- `coverage.cross_material` 字段说明：
  - `state`：同 `cross_material_state`（`pending | running | complete | incomplete | not_applicable`）；仅有一份或无交付材料时为 `not_applicable`。
  - `compared_pairs` / `total_pairs`：已完成与计划的两两交付文件比对对数（`C(N,2)`），纯本地确定性初筛，不产生额外模型调用。
  - `unmatched_files[]`：未与其他交付材料形成显式配对或同模板文件族关联的交付文件，每项含 `{file_id, name?, reason}`。
  - `bridge_evidence[]`：跨文件桥接、矛盾、别名冲突或重复副本线索，每项含 `{id?, label, from_file_id, to_file_id, locator_label?, quote?, status?}`，`status` 取 `matched | unmatched | conflict | uncertain`。
- 三轨进度与完成门槛：
  - 轨道一（原文覆盖）展示已读原文段数/文件数及可选的 `file_batches_done / file_batches_total`；「已读原文」仅表示文本已核验，不等同于规则已通过或全文无矛盾。
  - 轨道二（逐规则回执）沿用 `checked_pairs / total_pairs`、`local_pairs / ai_pairs`、`completed_points / total_points`。
  - 轨道三（跨材料关系与综合进度）结合 `synthesized_points / total_points`、`synthesis_steps_done / synthesis_steps_total` 与 `cross_material`。当 `cross_material_state` 为 `pending`、`running` 或 `incomplete` 时，进度百分比上限为 `99`，规则不提前发布为 `completed`、不递增 `results_version`；未满足完整终态条件前不得展示 100% 或「0 条跨材料矛盾」。
- 内部快照字段 `file_batch_version`、`cross_screen_digest`、`pulled_contract_units` 由服务端冻结并仅用于内部校验与续跑验证，不作为客户端入参，也不会在报告读视图中下发。
- 历史快照兼容（v1–v6 / LAYER-1223 / SHARE-1223）：存量快照保持只读冻结、绝不回写，缺少上述字段时原样省略，客户端不得伪造批次或跨材料配对计数。`POST /api/audits/:id/resume` 与 `POST /api/audits/:id/retry` 严格沿用父报告协议；满足短材料包快速条件的新任务继续走 SHARE-1223 直通路径（零额外模型调用），并同步生成纯本地 `cross_material` 覆盖结果。

### 存储容量统计与安全清理预览

以下接口沿用业务鉴权、当前工作区隔离（`user / manager / admin`），所有响应返回 `Cache-Control: no-store`。

| 方法与路径 | 别名 | 说明 |
| --- | --- | --- |
| `GET /api/storage/stats` | `GET /api/storage/summary` | 查询当前工作区存储容量分布、可回收空间及保留策略。 |
| `POST /api/storage/cleanup/preview` | — | 只读扫描并生成可清理项与受保护项明细，签发 15 分钟有效的 `preview_key`。 |
| `POST /api/storage/cleanup/execute` | `POST /api/storage/cleanup/commit` | 提交 `preview_key` 执行两阶段清理，支持 `Idempotency-Key` 幂等重放。 |

- **`GET /api/storage/stats`（`/api/storage/summary`）响应**：
  - 顶层返回 `{total_bytes, formal_bytes, temp_bytes, reclaimable_bytes, categories[], retention_policy}`。
  - `categories[]` 固定按正式与临时两类输出 6 项，每项含 `{key, label, kind:"formal"|"temporary", bytes, item_count, protected_count, reclaimable_bytes, breakdown?}`：
    - 正式数据（`kind="formal"`，`reclaimable_bytes=0`，始终锁定不可清理）：`originals`（原件与附件）、`parses`（文档解析缓存）、`formal_records`（正式审核与审批记录）。
    - 临时与可评估数据（`kind="temporary"`）：`temp_artifacts`（临时审核产物）、`trash`（回收站记录）、`orphan_blobs`（孤立原件与解析缓存）。
  - `retention_policy` 返回 `{failed_temp_days, trash_days, auto_cleanup_enabled}`，默认 `{7, 7, false}`。
- **`POST /api/storage/cleanup/preview` 请求与响应**：
  - 可选请求体 `{categories?: string[], older_than_days?: number, include_trash?: boolean}`。`categories` 仅允许 `temp_artifacts`、`trash`、`orphan_blobs`；传入正式分类（`originals` / `parses` / `formal_records`）、未知分类或越界天数（非 `0..3650` 整数）返回 `422`。
  - 返回 `{preview_key, expires_at, total_reclaimable_bytes, candidate_count, protected_count, protected_summary, items[]}`。
  - `preview_key` 由服务端 HMAC 签名，强绑定当前工作区与操作人，有效期 **15 分钟**、单次消费。
  - `items[]` 每项含 `{id, kind, category, title, bytes, created_at, status:"reclaimable"|"protected", protection_reason?, protection_detail?}`；受保护原因 `protection_reason` 取 `in_flight`、`approval_locked`、`referenced` 或 `retention_policy`。
- **`POST /api/storage/cleanup/execute`（`/api/storage/cleanup/commit`）请求与响应**：
  - 请求体必传 `{"preview_key":"..."}`，建议携带 `Idempotency-Key` 请求头。同工作区、同操作人以相同 `Idempotency-Key` 与相同 `preview_key` 重放时直接返回上次结果；同键异 `preview_key` 返回 `409`。
  - 缺少 `preview_key`、凭证过期、签名无效、非原操作人/工作区或已使用均返回 `409`，客户端须重新预览。
  - 执行成功返回 `{freed_bytes, deleted_count, skipped_count, deleted_items[], skipped_items[]}`，同时在工作区记录 `type="change"`、`action="storage_cleanup"` 审计流水，并在事务提交后清扫无引用磁盘对象。
- **五重安全保护（预览及执行提交事务内均在文件锁与数据库事务中二次复核）**：
  1. **在途任务保护（`in_flight`）**：`queued`、`running` 任务以及存在活跃续跑子任务的临时产物与记录严禁清理。
  2. **审批锁定保护（`approval_locked`）**：已送审、待签批或存在任意审批历史的报告、快照及关联文件永不清理；若预览后至执行前新发起审批，执行阶段自动跳过并记入 `skipped_items`。
  3. **合规留存与五门禁释放保护（`retention_policy`）**：合同规则、角色授权、经理指派等受留存约束记录永不清理；未超 `failed_temp_days` / `trash_days` 保留期的失败临时产物与回收站记录受保护；已完成审核的临时产物仅在全部 5 项完结门禁满足时释放（终态为 `completed`、全量结果落盘且带 64 位十六进制 `strict_digest` 且无待重试点、`coverage.state="complete"` 且 `strictComplete(rule_review)`、`evidence_index` 与最终 `citations` 已落盘、无活跃续跑子任务），`interrupted / failed / partial_success` 任务保留断点临时产物以便续跑。
  4. **引用完整性保护（`referenced`）**：仍被有效资料、单文档附件、审批快照、合同规则、解析版本或审核快照引用的原件 Blob 与解析缓存永不清理。
  5. **历史局部重跑父本保护（`referenced`）**：仍被既有局部重跑子报告依赖的父报告底稿永不清理。
- **默认关闭自动清理**：`auto_cleanup_enabled` 默认为 `false`，系统不在后台静默删除回收站记录或失败任务临时产物，所有空间回收均须显式预览并二次确认。

### 环境变量开关与零 DDL 回滚语义

| 环境变量 | 默认值 | 含义与校验 |
| --- | --- | --- |
| `AUDIT_FILE_BATCH` | `1`（`true`） | 控制新建默认 v6 共享审核是否冻结 `file_batch_version=1`（按文件分批核验与三轨进度）。设为 `0` / `false` 后新任务即刻切回既有 SHARE-1223 路径；非法布尔值启动报错。 |
| `AUDIT_AUTO_CLEANUP_TEMP` | `false` | 控制存储保留策略的 `auto_cleanup_enabled` 开关，默认关闭；非法布尔值启动报错。 |
| `AUDIT_FAILED_TEMP_DAYS` | `7` | 失败/中断/部分完成任务的临时审核产物保留天数（正整数）；非法值启动报错。 |
| `AUDIT_TRASH_DAYS` | `7` | 回收站记录进入可清理评估前的保留天数（正整数）；非法值启动报错。 |

- **零 DDL 约束**：BATCH-1224 不新增数据表，不修改既有表结构或索引，`ma_schema_migrations` 维持在 **v6**。分批检查点与临时产物复用既有 `ma_entities` 表（`kind='audit_temp'`、`parent_id=<audit_id>`、`name=<artifact_key>`），并在 `DELETE /api/records/:id/purge` 及五门禁完结时随事务原子释放。
- **瞬时回滚**：仅需设置 `AUDIT_FILE_BATCH=0` 并重启服务，即可使新建审核立刻回退至既有 SHARE-1223 v6 流程，无需数据库回迁；存量 v1–v6、LAYER-1223、SHARE-1223 及已生成的 `file_batch_version=1` 快照各自按冻结版本独立可读可续跑。
