import { clsx, type ClassValue } from 'clsx'
import { extendTailwindMerge } from 'tailwind-merge'

// The sizes of the type scale, so that a text size is not mistaken for a text colour.
const merge = extendTailwindMerge({
  extend: { classGroups: { 'font-size': [{ text: ['xs', 'sm', 'base', 'lg', 'xl', 'figure'] }] } },
})

export const cn = (...names: ClassValue[]) => merge(clsx(names))
