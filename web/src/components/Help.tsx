import { MOD } from './Palette'
import { Dialog } from './ui/dialog'
import { Kbd } from './ui/kbd'

const KEYS: [string, [string[], string][]][] = [
  [
    'Differences',
    [
      [['n', 'j'], 'Next'],
      [['p', 'k'], 'Previous'],
      [['↑', '↓'], 'Move in the list, Enter selects'],
      [['/'], 'Search'],
      [['Esc'], 'Leave the search, then clear the selection'],
    ],
  ],
  [
    'Page',
    [
      [['1', '…', '5'], 'Side by side, slider, overlay, difference, heatmap'],
      [['+', '-'], 'Zoom in, zoom out'],
      [['0'], 'Zoom to 100%'],
      [['f'], 'Fit to width'],
      [[`${MOD}wheel`], 'Zoom around the pointer'],
      [['←', '→'], 'Move the slider, when it has the focus'],
      [['b'], 'Boxes: all, selected only, none'],
    ],
  ],
  [
    'Window',
    [
      [['l'], 'Show or hide the list'],
      [['i'], 'Show or hide the inspector'],
      [['.'], 'Focus on the pages'],
      [[`${MOD}K`], 'All commands'],
      [['?'], 'This list'],
    ],
  ],
]

export default function Help({ onClose }: { onClose: () => void }) {
  return (
    <Dialog title="Keyboard shortcuts" onClose={onClose}>
      <div className="space-y-5">
        {KEYS.map(([group, keys]) => (
          <section key={group} aria-labelledby={`keys-${group}`}>
            <h3 id={`keys-${group}`} className="mb-1.5 font-semibold">
              {group}
            </h3>
            <dl className="space-y-1.5">
              {keys.map(([names, action]) => (
                <div key={action} className="flex items-center justify-between gap-6">
                  <dt className="order-2 flex shrink-0 items-center gap-1">
                    {names.map((k) => (k === '…' ? <span key={k}>…</span> : <Kbd key={k}>{k}</Kbd>))}
                  </dt>
                  <dd className="text-muted">{action}</dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
      </div>
    </Dialog>
  )
}
