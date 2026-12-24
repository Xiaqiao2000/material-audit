// Synthetic PC browser tests for ENGINE-1223-FE:
// - All 19 new diagnostic codes + legacy codes in AuditModelDiagnostics
// - Four-state distinction (明确未勾选 / 未辨认 / 回执不完整 / 业务未填写)
// - Completed report diagnostics do not imply final audit failure
// - Word (.docx/.doc) image-number locators (no "第 6 页", no single-image retry,
//   no-option image missing text not misreported as checkbox pending) & PDF compatibility
//
// Usage:
//   node tests/frontend_engine1223_diag.mjs

import { runPC } from './frontend_pc_runner.mjs'

const NEW_19_CODES = [
  // 分组核验 11 个
  ['checks_group_fields', '证据组回执字段不完整或多余', '回执不完整', 'strict_review'],
  ['checks_group_reason', '证据组回执缺少核验理由', '回执不完整', 'strict_review'],
  ['checks_group_arrays', '证据组回执列表结构无效', '回执不完整', 'strict_review'],
  ['checks_group_missing', '证据组回执遗漏待核组号', '回执不完整', 'strict_review'],
  ['checks_group_duplicate', '证据组回执组号重复', '回执不完整', 'strict_review'],
  ['checks_group_unknown', '证据组回执包含无效组号', '回执不完整', 'strict_review'],
  ['checks_group_empty', '相关证据组缺少引用原片', '回执不完整', 'strict_review'],
  ['checks_group_class', '证据组结论分类无效', '回执不完整', 'strict_review'],
  ['checks_group_type', '证据组回执字段类型无效', '回执不完整', 'strict_review'],
  ['checks_group_source', '证据组引用原片无效或越组', '回执不完整', 'strict_review'],
  ['checks_group_repair', '证据组补核回执与原窗口不一致', '回执不完整', 'strict_review'],
  // 全文阅读勾选 3 个
  ['reading_selection_missing', '全文阅读缺少勾选回执', '回执不完整', 'full_reading'],
  ['reading_selection_count', '全文阅读勾选回执数量不符', '回执不完整', 'full_reading'],
  ['reading_selection_state', '全文阅读勾选状态与原文不符', '回执不完整', 'full_reading'],
  // 视觉复选框 5 个
  ['vision_checkbox_label', '视觉复选框选项标签不符', '回执不完整', 'vision'],
  ['vision_checkbox_count', '视觉复选框数量不符', '回执不完整', 'vision'],
  ['vision_checkbox_state', '视觉复选框勾选状态不一致', '回执不完整', 'vision'],
  ['vision_checkbox_location', '视觉复选框位置未对齐', '回执不完整', 'vision'],
  ['vision_checkbox_uncertain', '视觉复选框勾选状态未辨认', '未辨认', 'vision'],
]

// Tiny valid 1x1 PNG for mocked checkbox crop preview
const ONE_BY_ONE_PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a8L8AAAAASUVORK5CYII=',
  'base64',
)

runPC('ENGINE-1223-FE diagnostics & Word image locators', async (page, base) => {
  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const wordConfirmCalls = []
  const now = '2026-12-23T10:30:00Z'

  function check(cond, label) {
    if (!cond) throw new Error('Assertion failed: ' + label)
    checks.push(label)
  }

  async function checkDesktopFit(label) {
    const metrics = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }))
    check(
      metrics.scrollWidth <= metrics.innerWidth + 1,
      `desktop 1440x900 no horizontal overflow (${label}: ${metrics.scrollWidth} <= ${metrics.innerWidth})`,
    )
  }

  const user = {
    id: 'qa-e1223-user',
    role: 'user',
    username: 'qa_e1223',
    display_name: '合成诊断测试员',
    status: 'active',
  }

  const model = {
    id: 'e1223-model-1',
    name: '合成审核模型',
    enabled: true,
    is_default_audit: true,
    is_default_vision: true,
    capabilities: { supports_text: true, supports_vision: true, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-e1223-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 2,
    max_concurrency: 1,
    supports_json_mode: true,
    temperature: 0,
  }

  const syntheticPoints = [
    {
      id: 'pt-1',
      code: 'E23-01',
      title: '巡检勾选与留痕核验',
      category: '交付核对',
      rule_type: 'mandatory',
      severity: 'normal',
      standard: '巡检表单勾选状态清晰且与原文一致',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '核对原件并补全留痕',
    },
    {
      id: 'pt-2',
      code: 'E23-02',
      title: '演练记录完整性核验',
      category: '交付核对',
      rule_type: 'mandatory',
      severity: 'normal',
      standard: '演练步骤及验收意见需完整留存',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充清晰演练记录',
    },
  ]

  const allModelIssues = [
    ...NEW_19_CODES.map(([code, , , stage], idx) => ({
      at: `2026-12-23T10:${String(10 + idx).padStart(2, '0')}:05Z`,
      group: stage === 'strict_review' ? (idx % 3) + 1 : undefined,
      groups: stage === 'strict_review' ? 3 : undefined,
      attempt: 1,
      phase: 'validate',
      reason: stage === 'vision' ? 'checkbox_mismatch' : 'validation_failed',
      validation_code: code,
      retry_of_reason: idx > 0 ? 'validation_failed' : undefined,
      retry_of_code: idx > 0 ? NEW_19_CODES[idx - 1][0] : undefined,
      message: '', // intentionally empty to verify Chinese mapping fallback
      duration_ms: 820 + idx * 15,
      timeout_sec: 120,
      next: 'retry',
      delay_ms: 500,
      stage,
      stream: true,
      json_mode: true,
    })),
    {
      at: '2026-12-23T10:34:00Z',
      attempt: 1,
      phase: 'read_body',
      reason: 'timeout',
      message: '读取网关响应超时',
      duration_ms: 180001,
      timeout_sec: 180,
      next: 'split_points',
      stage: 'strict_review',
    },
    // Legacy compatibility row
    {
      at: '2026-12-23T10:35:00Z',
      group: 2,
      groups: 3,
      attempt: 2,
      phase: 'validate',
      reason: 'validation_failed',
      validation_code: 'checks_group_invalid',
      retry_of_reason: 'validation_failed',
      retry_of_code: 'group_source_range',
      message: '分组回执与原窗口不符，已触发重试并恢复',
      duration_ms: 910,
      timeout_sec: 120,
      next: 'retry',
      delay_ms: 400,
      stage: 'strict_review',
    },
  ]

  const completedAuditWithDiag = {
    id: 'diag-completed-19',
    title: '合成终态已完成含19项重试过程记录报告',
    mode: 'audit',
    review_stage: 'standard',
    notes: '',
    status: 'completed',
    operation_id: 'op-diag-completed-19',
    parent_audit_id: '',
    parent_audit: null,
    source_upload_operations: [],
    child_audits: [],
    created_at: now,
    finished_at: now,
    auto_submit: false,
    strict_full_text: true,
    fast_full_text: false,
    model,
    model_retries: allModelIssues.length,
    model_issues_omitted: 0,
    model_issues: allModelIssues,
    materials: [
      {
        id: 'mat-clean-word',
        snapshot_file_id: 'mat-clean-word',
        material_id: 'mat-clean-word',
        name: '合成无选项留空表.docx',
        display_filename: '合成无选项留空表.docx',
        parse_status: 'parsed',
        char_count: 1280,
        pages: 0,
        purpose: 'delivery',
        checkbox_state: 'complete',
        checkbox_review: { version: 1, checked: 0, unchecked: 3, unknown: 0 },
      },
    ],
    contracts: [],
    rule_versions: [],
    points: syntheticPoints,
    summary: { total: 2, pass: 2 },
    results: syntheticPoints.map((pt, idx) => ({
      ...pt,
      point_id: pt.id,
      verdict: 'pass',
      method: 'ai',
      reason: `终态核验通过 ${idx + 1}`,
      suggestion: '',
      citations: [],
    })),
    coverage: {
      state: 'complete',
      total_segments: 6,
      reviewed_segments: 6,
      total_files: 1,
      reviewed_files: 1,
      checkbox_state: 'complete',
      files: [
        {
          id: 'mat-clean-word',
          name: '合成无选项留空表.docx',
          contract: false,
          total_segments: 6,
          reviewed_segments: 6,
          status: 'complete',
          checkbox_state: 'complete',
          checkbox_review: { version: 1, checked: 0, unchecked: 3, unknown: 0 },
        },
      ],
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 6,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    },
  }

  const wordCoverageAudit = {
    id: 'diag-word-coverage',
    title: '合成Word图号与无选项文字缺失覆盖报告',
    mode: 'audit',
    review_stage: 'standard',
    notes: '',
    status: 'completed',
    operation_id: 'op-diag-word-coverage',
    parent_audit_id: '',
    parent_audit: null,
    source_upload_operations: [],
    child_audits: [],
    created_at: now,
    finished_at: now,
    auto_submit: false,
    strict_full_text: true,
    fast_full_text: false,
    model,
    materials: [
      {
        id: 'mat-word-checkbox',
        snapshot_file_id: 'mat-word-checkbox',
        material_id: 'mat-word-checkbox',
        name: '备份恢复演练记录.docx',
        display_filename: '备份恢复演练记录.docx',
        parse_status: 'parsed_with_warning',
        char_count: 1147,
        pages: 6,
        purpose: 'delivery',
        warnings: ['嵌入图片 6（验收意见表）复选框待核（识读）：清单与正文不一致，请核对原件。'],
        checkbox_state: 'pending',
        checkbox_review: {
          version: 1,
          checked: 4,
          unchecked: 2,
          unknown: 1,
          pending_images: 1,
          pending_items: 1,
          pending_pages: [6],
          can_redetect: true,
        },
        readability: {
          state: 'partial',
          pages: 6,
          char_count: 1147,
          pending_scan_pages: 1,
          manual_review_pages: [6],
          reason: '嵌入图片 6（验收意见表）复选框待核（识读）：清单与正文不一致，请核对原件。',
        },
      },
      {
        id: 'mat-word-textonly',
        snapshot_file_id: 'mat-word-textonly',
        material_id: 'mat-word-textonly',
        name: '系统日志巡检.docx',
        display_filename: '系统日志巡检.docx',
        parse_status: 'parsed_with_warning',
        char_count: 860,
        pages: 0,
        purpose: 'delivery',
        warnings: ['嵌入图片 6（系统日志截图）扫描内容待人工复核：已保留识读到的部分文字，请下载原件核对其余内容。'],
        checkbox_state: 'complete',
        checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 0, pending_images: 0, pending_items: 0, pending_pages: [] },
        readability: {
          state: 'partial',
          pages: 0,
          char_count: 860,
          pending_scan_pages: 1,
          manual_review_pages: [6],
          reason: '嵌入图片 6（系统日志截图）扫描内容待人工复核：已保留识读到的部分文字，请下载原件核对其余内容。',
        },
      },
      {
        id: 'mat-pdf-unchecked',
        snapshot_file_id: 'mat-pdf-unchecked',
        material_id: 'mat-pdf-unchecked',
        name: '标准交付单.pdf',
        display_filename: '标准交付单.pdf',
        parse_status: 'parsed',
        char_count: 1800,
        pages: 4,
        purpose: 'delivery',
        checkbox_state: 'complete',
        checkbox_review: { version: 1, checked: 0, unchecked: 5, unknown: 0 },
      },
    ],
    contracts: [],
    rule_versions: [],
    points: syntheticPoints,
    summary: { total: 2, pass: 1, doubt: 1, manual_review_required: true },
    manual_review_files: [
      {
        id: 'mat-word-textonly',
        name: '系统日志巡检.docx',
        pages: [6],
        warnings: ['嵌入图片 6 扫描内容待人工复核'],
        purpose: 'delivery',
      },
      {
        id: 'mat-word-fallback',
        name: '历史备忘.doc',
        pages: [4],
        warnings: [],
        purpose: 'delivery',
      },
      {
        id: 'mat-pdf-manual',
        name: '扫描验收单.pdf',
        pages: [3],
        warnings: ['第 3 页扫描内容待人工复核'],
        purpose: 'delivery',
      },
    ],
    results: syntheticPoints.map((pt, idx) => ({
      ...pt,
      point_id: pt.id,
      verdict: idx === 0 ? 'doubt' : 'pass',
      method: 'ai',
      reason: idx === 0 ? '嵌入图片 6 复选框待核' : '符合要求',
      suggestion: '',
      citations: [],
    })),
    coverage: {
      state: 'complete',
      total_segments: 10,
      reviewed_segments: 10,
      total_files: 3,
      reviewed_files: 2,
      checkbox_state: 'pending',
      files: [
        {
          id: 'mat-word-checkbox',
          name: '备份恢复演练记录.docx',
          contract: false,
          total_segments: 4,
          reviewed_segments: 4,
          status: 'manual',
          checkbox_state: 'pending',
          checkbox_review: {
            version: 1,
            checked: 4,
            unchecked: 2,
            unknown: 1,
            pending_images: 1,
            pending_items: 1,
            pending_pages: [6],
          },
          message: '嵌入图片 6（验收意见表）复选框待核（识读）',
        },
        {
          id: 'mat-word-textonly',
          name: '系统日志巡检.docx',
          contract: false,
          total_segments: 3,
          reviewed_segments: 3,
          status: 'manual',
          checkbox_state: 'complete',
          checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 0 },
          message: '嵌入图片 6（系统日志截图）扫描内容待人工复核：部分文字未能识读',
        },
        {
          id: 'mat-pdf-unchecked',
          name: '标准交付单.pdf',
          contract: false,
          total_segments: 3,
          reviewed_segments: 3,
          status: 'complete',
          checkbox_state: 'complete',
          checkbox_review: { version: 1, checked: 0, unchecked: 5, unknown: 0 },
        },
      ],
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 2,
        total_units: 10,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 4,
        total_pairs: 4,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    },
  }

  const materialsList = [
    {
      id: 'mat-word-checkbox',
      name: '备份恢复演练记录.docx',
      folder_id: '',
      purpose: 'delivery',
      tag_ids: [],
      notes: '',
      parse_status: 'parsed_with_warning',
      sha256: 'sha-word-cb',
      size: 48000,
      archive_path: '',
      archive_name: '',
      revision_id: 'rev-1',
      parse_version_id: 'pv-word-cb',
      pages: 6,
      char_count: 1147,
      warnings: ['嵌入图片 6（验收意见表）复选框待核（识读）：清单与正文不一致，请核对原件。'],
      created_at: now,
      checkbox_state: 'pending',
      checkbox_review: {
        version: 1,
        checked: 4,
        unchecked: 2,
        unknown: 1,
        pending_images: 1,
        pending_items: 1,
        pending_figures: [6],
        pending_pages: [6],
        can_redetect: true, // intentionally true to prove Word never renders single-image retry
      },
      readability: {
        state: 'partial',
        pages: 6,
        char_count: 1147,
        pending_scan_pages: 1,
        manual_review_pages: [6],
        reason: '嵌入图片 6（验收意见表）复选框待核（识读）：清单与正文不一致，请核对原件。',
      },
      image_gaps: [
        {
          figure_index: 7,
          locator_label: '嵌入图片 7',
          media_part: 'word/media/image7.emf',
          format: 'emf',
          state: 'unknown',
          reason_code: 'unsupported_vector_emf',
          reason: 'EMF 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
        {
          figure_index: 8,
          locator_label: '嵌入图片 8',
          media_part: 'word/media/image8.wmf',
          format: 'wmf',
          state: 'unknown',
          reason_code: 'unsupported_vector_wmf',
          reason: 'WMF 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
        {
          figure_index: 9,
          locator_label: '嵌入图片 9',
          media_part: 'word/media/image9.svg',
          format: 'svg',
          state: 'unknown',
          reason_code: 'unsupported_vector_svg',
          reason: 'SVG 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
      ],
    },
    {
      id: 'mat-word-image-gaps',
      name: '矢量截图说明.docx',
      folder_id: '',
      purpose: 'delivery',
      tag_ids: [],
      notes: '',
      parse_status: 'parsed_with_warning',
      sha256: 'sha-word-gap',
      size: 29000,
      archive_path: '',
      archive_name: '',
      revision_id: 'rev-gap',
      parse_version_id: 'pv-word-gap',
      pages: 0,
      char_count: 540,
      warnings: [
        '嵌入图片 1无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
        '嵌入图片 2无法解码（WMF 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
        '嵌入图片 3无法解码（SVG 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
      ],
      created_at: now,
      checkbox_state: 'complete',
      checkbox_review: {
        version: 1,
        checked: 0,
        unchecked: 0,
        unknown: 0,
        pending_images: 0,
        pending_items: 0,
        pending_figures: [],
      },
      readability: {
        state: 'partial',
        pages: 0,
        char_count: 540,
        reason: '嵌入图片 1无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
      },
      image_gaps: [
        {
          figure_index: 1,
          locator_label: '嵌入图片 1',
          media_part: 'word/media/image1.emf',
          format: 'emf',
          state: 'unknown',
          reason_code: 'unsupported_vector_emf',
          reason: 'EMF 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
        {
          figure_index: 2,
          locator_label: '嵌入图片 2',
          media_part: 'word/media/image2.wmf',
          format: 'wmf',
          state: 'unknown',
          reason_code: 'unsupported_vector_wmf',
          reason: 'WMF 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
        {
          figure_index: 3,
          locator_label: '嵌入图片 3',
          media_part: 'word/media/image3.svg',
          format: 'svg',
          state: 'unknown',
          reason_code: 'unsupported_vector_svg',
          reason: 'SVG 矢量图暂不支持离线直接识读',
          remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
        },
      ],
    },
    {
      id: 'mat-word-textonly',
      name: '系统日志巡检.docx',
      folder_id: '',
      purpose: 'delivery',
      tag_ids: [],
      notes: '',
      parse_status: 'parsed_with_warning',
      sha256: 'sha-word-txt',
      size: 32000,
      archive_path: '',
      archive_name: '',
      revision_id: 'rev-2',
      parse_version_id: 'pv-word-txt',
      pages: 0,
      char_count: 860,
      warnings: ['嵌入图片 6（系统日志截图）扫描内容待人工复核：已保留识读到的部分文字，请下载原件核对其余内容。'],
      created_at: now,
      checkbox_state: 'complete',
      checkbox_review: {
        version: 1,
        checked: 0,
        unchecked: 0,
        unknown: 0,
        pending_images: 0,
        pending_items: 0,
        pending_pages: [],
      },
      readability: {
        state: 'partial',
        pages: 0,
        char_count: 860,
        pending_scan_pages: 1,
        manual_review_pages: [6],
        reason: '嵌入图片 6（系统日志截图）扫描内容待人工复核：已保留识读到的部分文字，请下载原件核对其余内容。',
      },
    },
    {
      id: 'mat-doc-legacy',
      name: '历史备忘.doc',
      folder_id: '',
      purpose: 'delivery',
      tag_ids: [],
      notes: '',
      parse_status: 'parsed_with_warning',
      sha256: 'sha-doc-leg',
      size: 26000,
      archive_path: '',
      archive_name: '',
      revision_id: 'rev-3',
      parse_version_id: 'pv-doc-leg',
      pages: 0,
      char_count: 420,
      warnings: ['第 6 图扫描内容待人工复核：图片分辨率偏低，请核对原件。'],
      created_at: now,
      readability: {
        state: 'partial',
        pages: 0,
        char_count: 420,
        pending_scan_pages: 1,
        manual_review_pages: [6],
        reason: '第 6 图扫描内容待人工复核：图片分辨率偏低，请核对原件。',
      },
    },
    {
      id: 'mat-pdf-6',
      name: '扫描验收单.pdf',
      folder_id: '',
      purpose: 'delivery',
      tag_ids: [],
      notes: '',
      parse_status: 'parsed_with_warning',
      sha256: 'sha-pdf-6',
      size: 92000,
      archive_path: '',
      archive_name: '',
      revision_id: 'rev-4',
      parse_version_id: 'pv-pdf-6',
      pages: 10,
      char_count: 2400,
      warnings: ['第 6 页复选框待核（识读）：清单与正文不一致，请核对原件。'],
      created_at: now,
      checkbox_state: 'pending',
      checkbox_review: {
        version: 1,
        checked: 2,
        unchecked: 1,
        unknown: 1,
        pending_images: 1,
        pending_items: 1,
        pending_pages: [6],
        can_redetect: true,
      },
      readability: {
        state: 'partial',
        pages: 10,
        char_count: 2400,
        pending_scan_pages: 1,
        manual_review_pages: [6],
        reason: '第 6 页复选框待核（识读）：清单与正文不一致，请核对原件。',
      },
    },
  ]

  // Stateful mock for .docx embedded image manual confirmation & revoke
  let wordVersionSeq = 1
  const wordBaseMaterial = materialsList[0]
  let wordCurrentMaterial = {
    ...wordBaseMaterial,
    checkbox_review: { ...wordBaseMaterial.checkbox_review },
  }
  let wordItemState = {
    id: 'cb-word-fig6',
    page: 0,
    locator_label: '嵌入图片 6（验收意见表）',
    figure_index: 6,
    label: '验收通过',
    context: '验收结论：【复选框待核】验收通过  ☐暂缓验收',
    reason: '嵌入图片勾选状态待核实',
    reason_code: 'selection_uncertain',
    state: 'unknown',
    machine_state: 'unreadable',
    can_confirm: true,
    can_revoke: false,
    can_preview: true,
  }

  function buildWordCheckboxReview() {
    return {
      parse_version_id: wordCurrentMaterial.parse_version_id,
      can_redetect: false,
      checkbox_review: wordCurrentMaterial.checkbox_review,
      items: [{ ...wordItemState }],
      image_gaps: wordCurrentMaterial.image_gaps,
    }
  }

  const pdfCheckboxReviewPayload = {
    parse_version_id: 'pv-pdf-6',
    can_redetect: true,
    checkbox_review: materialsList.find((m) => m.id === 'mat-pdf-6').checkbox_review,
    items: [
      {
        id: 'cb-pdf-uncertain',
        page: 6,
        label: '异常项已整改',
        context: '巡检结论：☑正常  【复选框待核】异常项已整改',
        reason: '视觉勾选痕迹模糊，无法确认是否勾选',
        reason_code: 'selection_uncertain',
        state: 'unknown',
        machine_state: 'unreadable',
        can_confirm: true,
        can_revoke: false,
        can_preview: true,
      },
      {
        id: 'cb-img-locator',
        page: 6,
        locator_label: '嵌入图片 6（验收意见表）',
        label: '暂缓验收',
        context: '验收结论：☐通过  ☐暂缓验收',
        reason: '复选框清单或位置未能完整对应',
        reason_code: 'inventory_gap',
        state: 'unknown',
        can_confirm: false,
        can_revoke: false,
        can_preview: false,
      },
      {
        id: 'cb-explicit-unchecked',
        page: 6,
        label: '需补充演练',
        context: '☐需补充演练',
        reason: '',
        reason_code: 'confirmed',
        state: 'unchecked',
        confirmed_by: '合成核对员',
        confirmed_at: now,
        can_confirm: false,
        can_revoke: true,
        can_preview: true,
      },
    ],
  }

  page.on('pageerror', (err) => pageErrors.push(err.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })
  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-e1223-token')
  })

  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const pathname = url.pathname
    const ok = (data) => route.fulfill({ status: 200, json: { code: 0, data } })

    if (req.method() === 'PUT' && pathname === '/api/materials/mat-word-checkbox/checkbox-review/cb-word-fig6') {
      const body = req.postDataJSON()
      wordConfirmCalls.push(body)
      if (body.parse_version_id !== wordCurrentMaterial.parse_version_id) {
        return route.fulfill({ status: 409, json: { code: 'version_conflict', message: '解析版本已变化' } })
      }
      wordVersionSeq += 1
      const nextVersion = `pv-word-cb-v${wordVersionSeq}`
      if (body.action === 'revoke') {
        wordItemState = {
          ...wordItemState,
          state: 'unknown',
          confirmed_by: undefined,
          confirmed_at: undefined,
          can_confirm: true,
          can_revoke: false,
        }
        wordCurrentMaterial = {
          ...wordCurrentMaterial,
          parse_version_id: nextVersion,
          checkbox_state: 'pending',
          checkbox_review: {
            ...wordCurrentMaterial.checkbox_review,
            checked: 4,
            unchecked: 2,
            unknown: 1,
            pending_images: 1,
            pending_items: 1,
            pending_figures: [6],
            confirmed: 0,
          },
        }
      } else {
        const st = body.state
        const staysPending = st === 'unreadable'
        wordItemState = {
          ...wordItemState,
          state: st,
          confirmed_by: user.display_name,
          confirmed_at: now,
          can_confirm: false,
          can_revoke: true,
        }
        wordCurrentMaterial = {
          ...wordCurrentMaterial,
          parse_version_id: nextVersion,
          checkbox_state: staysPending ? 'pending' : 'complete',
          checkbox_review: {
            ...wordCurrentMaterial.checkbox_review,
            checked: st === 'checked' ? 5 : 4,
            unchecked: st === 'unchecked' ? 3 : 2,
            unknown: staysPending ? 1 : 0,
            pending_images: staysPending ? 1 : 0,
            pending_items: staysPending ? 1 : 0,
            pending_figures: staysPending ? [6] : [],
            pending_pages: staysPending ? [6] : [],
            confirmed: 1,
          },
        }
      }
      materialsList[0] = wordCurrentMaterial
      return ok(wordCurrentMaterial)
    }

    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${pathname}`)
      return route.fulfill({ status: 405, json: { code: 'method_not_allowed', message: 'synthetic test is read-only' } })
    }

    if (pathname === '/api/auth/me') return ok(user)
    if (pathname === '/api/workbench') return ok({ todos: [], projects: [], submissions: [] })
    if (pathname === '/api/ai-tasks') return ok({ items: [] })
    if (pathname === '/api/models') return ok({ items: [model], total: 1, page: 1, page_size: 50 })
    if (pathname === '/api/folders') return ok({ items: [], total: 0, page: 1, page_size: 50 })
    if (pathname === '/api/tags') return ok({ items: [], total: 0, page: 1, page_size: 50 })
    if (pathname === '/api/projects' || pathname === '/api/approval-projects') {
      return ok({ items: [], total: 0, page: 1, page_size: 50 })
    }
    if (pathname.startsWith('/api/approval-source/')) {
      return ok({ has_approval: false, approval: null, project_id: '', can_submit: false })
    }
    if (pathname === '/api/materials') {
      return ok({ items: materialsList, total: materialsList.length, page: 1, page_size: 20 })
    }
    if (pathname === '/api/materials/mat-word-checkbox') return ok(wordCurrentMaterial)
    if (pathname === '/api/materials/mat-word-checkbox/checkbox-review') return ok(buildWordCheckboxReview())
    if (pathname.startsWith('/api/materials/mat-word-checkbox/checkbox-review/') && pathname.endsWith('/preview')) {
      return route.fulfill({ status: 200, contentType: 'image/png', body: ONE_BY_ONE_PNG })
    }
    if (pathname === '/api/materials/mat-pdf-6') return ok(materialsList.find((m) => m.id === 'mat-pdf-6'))
    if (pathname === '/api/materials/mat-pdf-6/checkbox-review') return ok(pdfCheckboxReviewPayload)
    if (pathname.startsWith('/api/materials/mat-pdf-6/checkbox-review/') && pathname.endsWith('/preview')) {
      return route.fulfill({ status: 200, contentType: 'image/png', body: ONE_BY_ONE_PNG })
    }
    if (pathname === '/api/audits/diag-completed-19') return ok(completedAuditWithDiag)
    if (pathname === '/api/audits/diag-gap' || pathname === '/api/audits/diag-one-found') {
      const withFinding = pathname.endsWith('one-found')
      const finding = { ...completedAuditWithDiag.results[0], verdict: 'fail', category: 'contradiction', reason: '两份合成记录的总数不同' }
      return ok({
        ...completedAuditWithDiag,
        id: pathname.split('/').pop(), status: 'partial_success', remaining_points: withFinding ? 1 : 2,
        coverage: {
          ...completedAuditWithDiag.coverage,
          rule_review: { ...completedAuditWithDiag.coverage.rule_review, state: 'incomplete',
            synthesis_state: 'incomplete', checked_pairs: 4, synthesized_points: withFinding ? 1 : 0 },
        },
        summary: { incomplete: withFinding ? 1 : 2, fail: withFinding ? 1 : 0 },
        results: withFinding ? [finding] : [],
        cross_findings: withFinding ? [finding] : [],
      })
    }
    if (pathname === '/api/audits/diag-word-coverage') return ok(wordCoverageAudit)
    if (pathname.startsWith('/api/audits/') && pathname.endsWith('/lineage')) return ok({ items: [] })
    if (pathname.startsWith('/api/audits/') && pathname.endsWith('/approvals')) {
      return ok({ items: [], total: 0, page: 1, page_size: 20 })
    }
    if (pathname.startsWith('/api/audits/') && pathname.endsWith('/progress')) {
      return ok({
        status: 'completed',
        stage: 'finished',
        stage_label: '已完成',
        done_points: 2,
        total_points: 2,
        updated_at: now,
      })
    }
    return ok({ items: [], total: 0, page: 1, page_size: 20 })
  })

  // -------------------------------------------------------------------------
  // Scenario 1: Completed report with all 19 new diagnostic codes + 4 states
  // -------------------------------------------------------------------------
  await page.goto(`${base}/audits/diag-completed-19`)
  const diagPanel = page.locator('[data-model-diagnostics]')
  await diagPanel.waitFor({ state: 'visible' })

  const detailsEl = diagPanel.locator('details')
  const initiallyOpen = await detailsEl.evaluate((el) => el.open)
  check(initiallyOpen === false, 'completed report keeps diagnostics collapsed by default')

  const summaryText = await diagPanel.locator('[data-diagnostics-summary]').innerText()
  check(
    !summaryText.includes('失败与重试明细') &&
      summaryText.includes('调用异常与重试过程明细') &&
      summaryText.includes('不代表整份审核最终失败'),
    'collapsed diagnostics summary does not imply final audit failure',
  )

  await diagPanel.locator('[data-diagnostics-summary]').click()
  const processNote = await diagPanel.locator('[data-diagnostics-process-note]').innerText()
  check(
    processNote.includes('单次模型调用异常或校验重试的过程明细') &&
      processNote.includes('不代表整份审核最终失败'),
    'expanded process note clarifies single-call retry records do not mean overall audit failure',
  )

  const stateGuideText = await diagPanel.locator('[data-diagnostics-state-guide]').innerText()
  for (const stateLabel of ['明确未勾选', '未辨认', '回执不完整', '业务未填写']) {
    check(stateGuideText.includes(stateLabel), `diagnostics state guide distinguishes 「${stateLabel}」`)
  }
  check(
    stateGuideText.includes('已识别为空选框') &&
      stateGuideText.includes('视觉无法确认勾选状态') &&
      stateGuideText.includes('回执缺项、错位或校验未通过') &&
      stateGuideText.includes('表单或文本本身留空'),
    'diagnostics state guide explains clear non-overlapping semantics for all 4 states',
  )

  for (const [code, zhLabel, categoryLabel] of NEW_19_CODES) {
    const row = diagPanel.locator(`tbody tr[data-validation-code="${code}"]`)
    check((await row.count()) === 1, `diagnostic code ${code} rendered in table`)
    const rowText = await row.innerText()
    check(
      rowText.includes(code) && rowText.includes(zhLabel) && rowText.includes(`状态归类：${categoryLabel}`),
      `diagnostic code ${code} shows Chinese semantic "${zhLabel}" and category "${categoryLabel}"`,
    )
  }

  // Verify legacy code & retry_of_reason / retry_of_code compatibility
  check(
    (await diagPanel.innerText()).includes('拆分未完成的审核点补核'),
    'body deadline is distinguished from a refusal or a normal retry',
  )
  const legacyRow = diagPanel.locator('tbody tr[data-validation-code="checks_group_invalid"]')
  const legacyText = await legacyRow.innerText()
  check(
    legacyText.includes('证据组回执无效') &&
      legacyText.includes('checks_group_invalid') &&
      legacyText.includes('原片号无效或越组') &&
      legacyText.includes('group_source_range'),
    'legacy validation_code and retry_of_code remain backward-compatible',
  )
  await checkDesktopFit('completed report diagnostics with 19 codes')
  const crossTab = page.locator('[data-view-tab="cross"]')
  check((await crossTab.innerText()).includes('(0)'), 'finished clean report keeps a zero count')
  await page.goto(`${base}/audits/diag-gap`)
  for (const key of ['cross', 'noncontract']) {
    const tab = page.locator(`[data-view-tab="${key}"]`)
    const text = await tab.innerText()
    check(text.includes('未核完') && !text.includes('(0)'), `incomplete ${key} does not imply a final zero`)
    await tab.click()
    check((await page.locator('.secondary-surface').innerText()).includes('尚不能判断'), `incomplete ${key} carries an explanation`)
  }
  await page.goto(`${base}/audits/diag-one-found`)
  check((await crossTab.innerText()).includes('已列 1'), 'partial report preserves previously established findings')
  await crossTab.click()
  check((await page.locator('[data-special-finding="cross"]').innerText()).includes('两份合成记录的总数不同'), 'incomplete audit does not suppress a prior finding')
  await checkDesktopFit('incomplete cross report')

  // -------------------------------------------------------------------------
  // Scenario 2: Materials library Word image locators vs PDF page locators
  // -------------------------------------------------------------------------
  await page.goto(`${base}/materials`)
  await page.locator('.el-table__row').first().waitFor({ state: 'visible' })

  // 2a. Word .docx with "嵌入图片 6" checkbox pending -> shows image locator, 查看并确认 enabled, NO single-image retry
  const wordCbRow = page.locator('.el-table__row').filter({ hasText: '备份恢复演练记录.docx' }).first()
  const wordCbText = await wordCbRow.innerText()
  check(
    wordCbText.includes('复选框待核') && wordCbText.includes('嵌入图片 6'),
    'Word .docx checkbox-pending row displays 嵌入图片 6 locator',
  )
  check(
    !wordCbText.includes('第 6 页') && !wordCbText.includes('6 页'),
    'Word .docx checkbox-pending row never mislabels image 6 as 第 6 页',
  )
  check(
    (await wordCbRow.locator('[data-view-selections]').count()) === 1 &&
      (await wordCbRow.locator('[data-retry-selections]').count()) === 0,
    'Word .docx exposes manual checkbox confirmation (查看并确认) while hiding single-image retry',
  )

  // 2a-2. Pure undecodable EMF/WMF/SVG image_gaps .docx -> explicit remediation, NO fake checkbox controls
  const wordGapRow = page.locator('.el-table__row').filter({ hasText: '矢量截图说明.docx' }).first()
  const wordGapText = await wordGapRow.innerText()
  check(
    wordGapText.includes('嵌入图片 1–3') &&
      wordGapText.includes('待人工复核') &&
      !wordGapText.includes('复选框待核') &&
      !wordGapText.includes('第 1 页'),
    'Word .docx pure image_gaps row shows 嵌入图片 1–3 待人工复核 without fake checkbox pending or 第 1 页',
  )
  check(
    (await wordGapRow.locator('[data-view-selections]').count()) === 0 &&
      (await wordGapRow.locator('[data-retry-selections]').count()) === 0,
    'Word .docx pure image_gaps row never fabricates checkbox confirm or retry buttons',
  )

  // 2a-3. Open CheckboxReviewDialog on Word .docx -> verify 嵌入图片 6 preview, confirm/revoke/unreadable,
  //       hidden redetect button, and read-only EMF/WMF/SVG image_gaps remediation notice
  await wordCbRow.locator('[data-view-selections]').click()
  const wordDialog = page.locator('[data-checkbox-dialog]')
  await wordDialog.waitFor({ state: 'visible' })
  await wordDialog.locator('img[data-checkbox-preview]').waitFor({ state: 'visible' })

  const wordDialogText = await wordDialog.innerText()
  const wordLocText = await wordDialog.locator('[data-checkbox-location]').innerText()
  check(
    wordLocText.includes('嵌入图片 6（验收意见表）') &&
      !wordLocText.includes('第 6 页') &&
      !wordLocText.includes('第 0 页'),
    'Word .docx CheckboxReviewDialog displays 嵌入图片 6 locator and never 第 N 页',
  )
  check(
    (await wordDialog.locator('[data-retry-selections]').count()) === 0,
    'Word .docx CheckboxReviewDialog hides 重新识读疑点 button',
  )
  const gapsBox = wordDialog.locator('[data-checkbox-image-gaps]')
  await gapsBox.waitFor({ state: 'visible' })
  const gapsText = await gapsBox.innerText()
  check(
    (await gapsBox.locator('[data-image-gap-item]').count()) === 3 &&
      gapsText.includes('嵌入图片 7') && gapsText.includes('EMF') &&
      gapsText.includes('嵌入图片 8') && gapsText.includes('WMF') &&
      gapsText.includes('嵌入图片 9') && gapsText.includes('SVG') &&
      gapsText.includes('PNG/JPG') &&
      !gapsText.includes('第 7 页'),
    'Word .docx CheckboxReviewDialog renders explicit read-only EMF/WMF/SVG image_gaps remediation notice',
  )
  check(
    (await gapsBox.locator('button, input, [role="radio"]').count()) === 0,
    'CheckboxReviewDialog image_gaps notice is strictly read-only with zero fabricated confirm controls',
  )

  // Confirm as checked -> reloads with confirmed state
  await wordDialog.locator('.el-radio').filter({ hasText: '已勾选' }).click()
  await wordDialog.getByRole('button', { name: '保存确认' }).click()
  await wordDialog.locator('[data-checkbox-confirmed]').waitFor({ state: 'visible' })
  const wordConfirmedText = await wordDialog.locator('[data-checkbox-confirmed]').innerText()
  check(
    wordConfirmedText.includes('人工确认 · 已勾选') && wordConfirmCalls.length === 1 && wordConfirmCalls[0].state === 'checked',
    'Word .docx embedded image checkbox confirms as checked and updates version cleanly',
  )
  const wordFooterAfterConfirm = await wordDialog.locator('footer').innerText()
  check(
    wordFooterAfterConfirm.includes('嵌入图片') && !wordFooterAfterConfirm.includes('已人工确认的页面'),
    'Word .docx CheckboxReviewDialog footer references embedded image lock instead of scan pages',
  )

  // Revoke confirmation -> returns to confirmable state
  await wordDialog.getByRole('button', { name: '撤销确认' }).click()
  await wordDialog.getByRole('button', { name: '保存确认' }).waitFor({ state: 'visible' })
  check(
    wordConfirmCalls.length === 2 && wordConfirmCalls[1].action === 'revoke',
    'Word .docx embedded image checkbox revokes confirmation cleanly',
  )

  // Confirm as unreadable -> stays pending
  await wordDialog.locator('.el-radio').filter({ hasText: '无法辨认（未辨认）' }).click()
  await wordDialog.getByRole('button', { name: '保存确认' }).click()
  await wordDialog.locator('[data-checkbox-confirmed]').waitFor({ state: 'visible' })
  const wordUnreadableText = await wordDialog.locator('[data-checkbox-confirmed]').innerText()
  const wordHeaderText = await wordDialog.locator('header').innerText()
  check(
    wordUnreadableText.includes('人工确认 · 无法辨认（未辨认）') &&
      wordHeaderText.includes('复选框待核') &&
      wordConfirmCalls.length === 3 &&
      wordConfirmCalls[2].state === 'unreadable',
    'Word .docx embedded image unreadable decision stays pending and blocks silent clear',
  )
  await checkDesktopFit('Word .docx CheckboxReviewDialog with image_gaps')
  await page.keyboard.press('Escape')
  await wordDialog.waitFor({ state: 'hidden' })

  // 2b. Word .docx with no-option image missing text -> shows 嵌入图片 6, NOT 复选框待核, NOT 第 6 页
  const wordTextOnlyRow = page.locator('.el-table__row').filter({ hasText: '系统日志巡检.docx' }).first()
  const wordTextOnlyText = await wordTextOnlyRow.innerText()
  check(
    wordTextOnlyText.includes('嵌入图片 6') && wordTextOnlyText.includes('待人工复核'),
    'Word .docx no-option image text-missing row displays 嵌入图片 6 待人工复核',
  )
  check(
    !wordTextOnlyText.includes('复选框待核') &&
      !wordTextOnlyText.includes('第 6 页') &&
      !wordTextOnlyText.includes('待识读 1 页'),
    'Word .docx no-option image missing text is not misreported as checkbox pending or 第 6 页',
  )
  check(
    (await wordTextOnlyRow.locator('[data-retry-selections]').count()) === 0,
    'Word .docx no-option image row has no single-image retry button',
  )

  // 2c. Legacy .doc with "第 6 图" warning -> preserves 第 6 图, never 第 6 页, not 复选框待核
  const legacyDocRow = page.locator('.el-table__row').filter({ hasText: '历史备忘.doc' }).first()
  const legacyDocText = await legacyDocRow.innerText()
  check(
    legacyDocText.includes('第 6 图') && legacyDocText.includes('待人工复核') &&
      !legacyDocText.includes('第 6 页') && !legacyDocText.includes('复选框待核'),
    'Legacy .doc image warning displays 第 6 图 without 第 6 页 or false checkbox pending',
  )

  // 2d. PDF scan with "第 6 页" -> preserves 第 6 页 and single-page review/retry buttons
  const pdfRow = page.locator('.el-table__row').filter({ hasText: '扫描验收单.pdf' }).first()
  const pdfText = await pdfRow.innerText()
  check(
    pdfText.includes('第 6 页') && pdfText.includes('10 页') && pdfText.includes('复选框待核'),
    'PDF scan row preserves 第 6 页 and physical page count compatibility',
  )
  check(
    (await pdfRow.locator('[data-view-selections]').count()) === 1 &&
      (await pdfRow.locator('[data-retry-selections]').count()) === 1,
    'PDF scan row preserves checkbox review and retry buttons',
  )

  // 2e. Open CheckboxReviewDialog on PDF to verify 4-state clarity & explicit locator_label support
  await pdfRow.locator('[data-view-selections]').click()
  const cbDialog = page.locator('[data-checkbox-dialog]')
  await cbDialog.waitFor({ state: 'visible' })
  await cbDialog.locator('img[data-checkbox-preview]').waitFor({ state: 'visible' })

  const cbDialogText = await cbDialog.innerText()
  check(
    cbDialogText.includes('第 6 页') &&
      cbDialogText.includes('明确未勾选') &&
      cbDialogText.includes('未辨认') &&
      cbDialogText.includes('回执不完整') &&
      cbDialogText.includes('业务未填写'),
    'CheckboxReviewDialog displays PDF page locator and distinguishes all 4 states clearly',
  )
  check(
    (await cbDialog.locator('[data-checkbox-category]').innerText()).includes('未辨认'),
    'uncertain checkbox item shows 未辨认 state badge',
  )

  // Switch to item carrying explicit locator_label "嵌入图片 6（验收意见表）" + inventory_gap
  await cbDialog.locator('[data-checkbox-option]').nth(1).click()
  const imgLocHeading = await cbDialog.locator('[data-checkbox-location]').innerText()
  const imgCatText = await cbDialog.locator('[data-checkbox-category]').innerText()
  check(
    imgLocHeading.includes('嵌入图片 6（验收意见表）') && !imgLocHeading.includes('第 6 页'),
    'CheckboxReviewDialog renders explicit locator_label (嵌入图片 6) instead of 第 6 页',
  )
  check(
    imgCatText.includes('回执不完整'),
    'inventory_gap item clearly shows 回执不完整 category',
  )

  // Switch to confirmed explicit-unchecked item
  await cbDialog.locator('[data-checkbox-option]').nth(2).click()
  const uncheckedCatText = await cbDialog.locator('[data-checkbox-category]').innerText()
  const confirmedBoxText = await cbDialog.locator('[data-checkbox-confirmed]').innerText()
  check(
    uncheckedCatText.includes('明确未勾选') && confirmedBoxText.includes('明确未勾选'),
    'confirmed unchecked checkbox item clearly shows 明确未勾选',
  )
  await checkDesktopFit('materials library and CheckboxReviewDialog')
  await page.keyboard.press('Escape')
  await cbDialog.waitFor({ state: 'hidden' })

  // -------------------------------------------------------------------------
  // Scenario 3: ReportOverviewPanel manual_review_files + AuditCoveragePanel
  // -------------------------------------------------------------------------
  await page.goto(`${base}/audits/diag-word-coverage`)
  const manualAlert = page.locator('[data-manual-review-files]')
  await manualAlert.waitFor({ state: 'visible' })
  const manualAlertText = await manualAlert.innerText()
  check(
    manualAlertText.includes('系统日志巡检.docx') &&
      manualAlertText.includes('嵌入图片 6') &&
      !manualAlertText.includes('第 6 页'),
    'ReportOverviewPanel manual_review_files displays Word image locator (嵌入图片 6) and never 第 6 页',
  )
  check(
    manualAlertText.includes('历史备忘.doc') &&
      manualAlertText.includes('部分嵌入图片') &&
      !manualAlertText.includes('第 4 页'),
    'ReportOverviewPanel manual_review_files falls back to 部分嵌入图片 for Word without explicit image warnings',
  )
  check(
    manualAlertText.includes('扫描验收单.pdf') && manualAlertText.includes('第 3 页'),
    'ReportOverviewPanel manual_review_files preserves 第 3 页 for PDF scans',
  )

  const covPanel = page.locator('[data-audit-coverage]')
  await covPanel.waitFor({ state: 'visible' })
  const covHeadText = await covPanel.innerText()
  check(
    covHeadText.includes('10 / 10 段') && covHeadText.includes('2 / 3 份文件'),
    'AuditCoveragePanel preserves existing UI coverage count semantics',
  )
  const covWarnText = await covPanel.locator('[data-checkbox-warning]').innerText()
  check(
    covWarnText.includes('Word 嵌入图片') &&
      covWarnText.includes('重新解析原件') &&
      !covWarnText.includes('重新识读疑点'),
    'Word-only checkbox coverage warning does not suggest unsupported single-image retry',
  )

  const expandBtn = covPanel.getByRole('button', { name: '查看逐份明细' })
  if (await expandBtn.count()) {
    await expandBtn.click()
  }

  const covWordCbRow = covPanel.locator('[data-coverage-file="mat-word-checkbox"]')
  const covWordCbText = await covWordCbRow.innerText()
  check(
    covWordCbText.includes('嵌入图片 6') && !covWordCbText.includes('第 6 页'),
    'AuditCoveragePanel Word checkbox-pending row shows 嵌入图片 6 and never 第 6 页',
  )

  const covWordTextRow = covPanel.locator('[data-coverage-file="mat-word-textonly"]')
  const covWordTextText = await covWordTextRow.innerText()
  check(
    covWordTextText.includes('嵌入图片 6') &&
      covWordTextText.includes('需人工复核') &&
      !covWordTextText.includes('复选框待核') &&
      !covWordTextText.includes('第 6 页'),
    'AuditCoveragePanel Word no-option image row shows 嵌入图片 6 manual review without false checkbox pending',
  )

  const covPdfUncheckedRow = covPanel.locator('[data-coverage-file="mat-pdf-unchecked"]')
  const covPdfUncheckedText = await covPdfUncheckedRow.innerText()
  check(
    covPdfUncheckedText.includes('已逐段核验') &&
      covPdfUncheckedText.includes('已勾选 0，未勾选 5') &&
      !covPdfUncheckedText.includes('复选框待核'),
    'AuditCoveragePanel treats explicitly unchecked checkboxes as complete, not pending',
  )

  await checkDesktopFit('AuditCoveragePanel Word image locators')

  check(pageErrors.length === 0, pageErrors.length ? 'pageerrors: ' + pageErrors.join('; ') : 'zero browser pageerrors')
  check(consoleErrors.length === 0, consoleErrors.length ? 'console errors: ' + consoleErrors.join('; ') : 'zero browser console errors')
  check(unexpectedWrites.length === 0, unexpectedWrites.length ? 'unexpected writes: ' + unexpectedWrites.join(', ') : 'zero unexpected write requests')

  return checks
})
