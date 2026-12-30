import { Square, SquareDashed, SquareDot } from 'lucide-react'
import { artifactUrl, exportUrl } from '../api/client'
import type { ArtifactName } from '../api/types'
import type { BoxMode } from './labels'

export const BOX_ICON = { all: Square, selected: SquareDot, none: SquareDashed } satisfies Record<
  BoxMode,
  unknown
>

const IMAGES: [ArtifactName, string][] = [
  ['reference.png', 'Reference PNG'],
  ['target.png', 'Target PNG'],
  ['diff.png', 'Difference PNG'],
  ['heatmap.png', 'Heatmap PNG'],
  ['mask.png', 'Mask PNG'],
]

export interface ExportFile {
  label: string
  url: string
  /** File name; the server names the reports. */
  name: string
}

export const reportFiles = (id: string): ExportFile[] => [
  { label: 'Report JSON', url: exportUrl(id, 'json'), name: '' },
  { label: 'Report HTML', url: exportUrl(id, 'html'), name: '' },
  { label: 'Report Markdown', url: exportUrl(id, 'markdown'), name: '' },
]
export const imageFiles = (id: string): ExportFile[] =>
  IMAGES.map(([name, label]) => ({ label, url: artifactUrl(id, name), name }))

export function download({ url, name }: ExportFile) {
  const link = document.createElement('a')
  link.href = url
  link.download = name
  link.click()
}
