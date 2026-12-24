import { listRuleVersions, listVersionPoints } from '@/api/rules'
import type { MatchedTagRecommendation, RulePointItem, RuleSelectionInput, RuleVersionItem, TagItem } from '@/api/types'

export interface OptionalGroup {
  tag_id: string
  tag_name: string
  version_id: string
  version_name: string
  versions: RuleVersionItem[]
  mandatory_points: RulePointItem[]
  custom_points: RulePointItem[]
  selected_custom_ids: string[]
}

export function validCustomIds(options: RulePointItem[], keepIds: string[]): string[] {
  const keep = new Set(keepIds)
  return options.filter(p => keep.has(p.id)).map(p => p.id)
}

export function usableVersions(list: RuleVersionItem[]): RuleVersionItem[] {
  return list.filter((v) => v.status === 'published' || v.status === 'archived')
}

function pickDefaultVersion(usable: RuleVersionItem[]): RuleVersionItem | undefined {
  const published = usable.filter(v => v.status === 'published')
  const byTime = (a: RuleVersionItem, b: RuleVersionItem) =>
    String(b.updated_at ?? b.created_at ?? '').localeCompare(String(a.updated_at ?? a.created_at ?? ''))
  return (
    published.find((v) => v.is_latest) ??
    [...published].sort(byTime)[0] ??
    [...usable].sort(byTime)[0]
  )
}

export interface ComponentChoice {
  tag_id: string
  tag_name: string
  version_id: string
  selected_custom_ids: string[]
  match?: MatchedTagRecommendation
}

// Use matched points only for the exact version described by the recommendation.
// An expired choice must never silently switch to a different archived version.
export async function loadComponentGroup(
  choice: ComponentChoice, invalidVersions: string[] = [], invalidPoints: string[] = [],
): Promise<OptionalGroup | null> {
  const match = choice.match
  const versions = usableVersions(match?.available_versions ?? await listRuleVersions(choice.tag_id))
    .filter(v => !invalidVersions.includes(v.id))
  const preferred = versions.find(v => v.id === choice.version_id)
  const version = preferred ?? (match
    ? versions.find(v => v.id === match.recommended_version_id)
    : pickDefaultVersion(versions))
  if (!version || (!preferred && choice.version_id && version.status === 'archived')) return null
  const fromMatch = match && match.recommended_version_id === version.id
  const points = fromMatch
    ? [...(match.mandatory_points ?? []), ...(match.custom_points ?? [])]
    : await listVersionPoints(version.id)
  const custom = points.filter(p => (p.rule_type === 'custom' || p.rule_type === 'mandatory') && !invalidPoints.includes(p.id))
  return {
    tag_id: choice.tag_id, tag_name: choice.tag_name, versions,
    version_id: version.id, version_name: version.name,
    mandatory_points: [], custom_points: custom,
    selected_custom_ids: preferred ? validCustomIds(custom, choice.selected_custom_ids) : [],
  }
}

// The explicit marker distinguishes an intentionally empty selection from
// legacy clients that only sent additional options for a component version.
export function ruleSelections(cards: OptionalGroup[], global: OptionalGroup | null): RuleSelectionInput[] {
  const selected: RuleSelectionInput[] = cards.filter(g => g.version_id).map(g => ({
    tag_id: g.tag_id, version_id: g.version_id, selection_mode: 'explicit', point_ids: [...g.selected_custom_ids].sort(),
  }))
  if (global?.selected_custom_ids.length) {
    selected.push({ tag_id: global.tag_id, version_id: global.version_id, point_ids: [...global.selected_custom_ids].sort() })
  }
  return selected
}

// Always use the version that furnished the mandatory baseline. A newer
// publication between these reads must never mix two versions in one group.
export async function loadGlobalOptions(
  tags: TagItem[], mandatory: RulePointItem[], keepIds: string[] = [],
): Promise<OptionalGroup | null> {
  const tag = tags.find(t => t.is_global)
  const versionId = mandatory[0]?.version_id
  if (!tag || !versionId) return null
  const options = (await listVersionPoints(versionId)).filter(p => p.rule_type === 'custom')
  return {
    tag_id: tag.id, tag_name: tag.name, version_id: versionId, version_name: '当前通用版',
    versions: [], mandatory_points: mandatory, custom_points: options,
    selected_custom_ids: validCustomIds(options, keepIds),
  }
}

// Extra components are opt-in. Read their default versions only on demand,
// limiting simultaneous point-list requests even for a large workspace.
export async function browseOtherGroups(tags: TagItem[]): Promise<OptionalGroup[]> {
  const versions = await listRuleVersions()
  const queue = tags.filter(t => !t.is_global && t.status === 'active')
  const groups = new Map<string, OptionalGroup>()
  async function loadNext() {
    for (let tag = queue.shift(); tag; tag = queue.shift()) {
      const usable = usableVersions(versions.filter(v => v.tag_id === tag.id))
      const current = pickDefaultVersion(usable)
      if (!current) continue
      const points = await listVersionPoints(current.id)
      const options = points.filter(p => p.rule_type === 'custom' || p.rule_type === 'mandatory')
      if (!options.length) continue
      groups.set(tag.id, {
        tag_id: tag.id, tag_name: tag.name, version_id: current.id, version_name: current.name,
        versions: usable, mandatory_points: [],
        custom_points: options, selected_custom_ids: [],
      })
    }
  }
  await Promise.all(Array.from({ length: Math.min(4, queue.length) }, loadNext))
  return tags.flatMap(tag => groups.get(tag.id) ?? [])
}
