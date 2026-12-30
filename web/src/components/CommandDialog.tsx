import type { Action } from './Palette'
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from './ui/command'
import { Dialog } from './ui/dialog'
import { Kbd } from './ui/kbd'

export default function CommandDialog({ actions, onClose }: { actions: Action[]; onClose: () => void }) {
  const groups = [...new Set(actions.map((a) => a.group))]
  return (
    <Dialog title="Commands" hideTitle onClose={onClose} className="overflow-hidden">
      <Command label="Commands" loop>
        <CommandInput placeholder="Search commands" />
        <CommandList>
          <CommandEmpty>No command matches.</CommandEmpty>
          {groups.map((group) => (
            <CommandGroup key={group} heading={group}>
              {actions
                .filter((a) => a.group === group)
                .map(({ id, label, icon: Icon, keys, words, disabled, run }) => (
                  <CommandItem
                    key={id}
                    value={`${group} ${label}`}
                    keywords={words}
                    disabled={disabled}
                    onSelect={() => {
                      onClose()
                      run()
                    }}
                  >
                    <Icon size={15} strokeWidth={1.75} aria-hidden />
                    {label}
                    {keys && <Kbd className="ml-auto">{keys}</Kbd>}
                  </CommandItem>
                ))}
            </CommandGroup>
          ))}
        </CommandList>
      </Command>
    </Dialog>
  )
}
