import { Dialog } from './ui'

const KEYS: [string[], string][] = [
  [['n', 'j'], 'Next difference'],
  [['p', 'k'], 'Previous difference'],
  [['1', '…', '5'], 'View: side by side, slider, overlay, difference, heatmap'],
  [['+', '-'], 'Zoom in, zoom out'],
  [['0'], 'Zoom to 100%'],
  [['f'], 'Fit to width'],
  [['Ctrl/⌘', 'wheel'], 'Zoom around the pointer'],
  [['←', '→'], 'Move the slider, when it has the focus'],
  [['b'], 'Boxes: all, selected only, none'],
  [['i'], 'Show or hide the inspector'],
  [['/'], 'Search differences'],
  [['Esc'], 'Leave the search, then clear the selection'],
  [['?'], 'This list'],
]

export function Help({ onClose }: { onClose: () => void }) {
  return (
    <Dialog title="Keyboard shortcuts" onClose={onClose}>
      <dl className="grid grid-cols-[auto_1fr] items-baseline gap-x-5 gap-y-1.5">
        {KEYS.map(([keys, action]) => (
          <div key={action} className="contents">
            <dt className="flex gap-1">
              {keys.map((k) =>
                k === '…' ? (
                  <span key={k}>…</span>
                ) : (
                  <kbd key={k} className="min-w-5 border border-control px-1 text-center font-mono text-sm">
                    {k}
                  </kbd>
                ),
              )}
            </dt>
            <dd>{action}</dd>
          </div>
        ))}
      </dl>
    </Dialog>
  )
}
