import type { Component } from 'vue'
import type {
  AuditFileCheckItem,
  AuditSnapshotFileRef,
  CitationItem,
} from '@/api/types'
import type { ResolvedReadability } from '@/utils/readability'

export interface InspectorFindingItem {
  uid: string
  indexInFile: number
  source: 'result' | 'cross' | 'noncontract'
  pointId?: string
  code: string
  title: string
  verdict: string
  severity?: string
  ruleType?: string
  method?: string
  reviewGroup?: string
  checkMethod?: string
  fileCheck?: AuditFileCheckItem | null
  hasFileScope: boolean
  isActionable: boolean
  diagnosticCode?: string
  textSource?: string
  reason: string
  reasonDetail?: string
  reasonNeedsExpand?: boolean
  extraReasons: Array<{ tag: string; text: string }>
  specialTags: Array<'cross' | 'noncontract'>
  suggestion?: string
  suggestionDetail?: string
  suggestionNeedsExpand?: boolean
  contractBasis?: string
  citations: CitationItem[]
  inFileCitations: CitationItem[]
  inFileLocators: string[]
}

export interface InspectorBasisCitation {
  uid: string
  pointId?: string
  pointCode: string
  pointTitle: string
  sourceLabel: string
  contractBasis: string
  reason: string
  citation: CitationItem
  allCitations: CitationItem[]
}

export interface InspectorFileItem {
  uid: string
  fileId: string
  name: string
  bucket: 'contract' | 'material'
  extKey: 'PDF' | 'XLSX' | 'CSV' | 'DOCX' | 'TXT' | 'FILE'
  extLabel: string
  canonicalFullPath: string
  purposeLabel: string
  parseStatus: string
  readabilityKey: 'parsed' | 'parsed_with_warning' | 'raw_only' | 'failed'
  resolvedReadability: ResolvedReadability
  shortVolumeText: string
  readNote: string
  warnings: string[]
  scopedFindings: InspectorFindingItem[]
  notApplicableCount: number
  basisCitations: InspectorBasisCitation[]
  dispositionBadge: { label: string; cls: string; icon: Component } | null
  raw: AuditSnapshotFileRef
}

export interface InspectorFilePosition {
  index: number
  total: number
  prevUid: string
  nextUid: string
}

export interface OpenCitationContext {
  title?: string
  verdict?: string
  textSource?: string
  reason?: string
  reasonDetail?: string
  reasonNeedsExpand?: boolean
  suggestion?: string
  suggestionDetail?: string
  suggestionNeedsExpand?: boolean
  citations?: CitationItem[]
  isContractBasis?: boolean
}
