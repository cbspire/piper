import axe from 'axe-core'

/** Accessibility violations of the document; jsdom has no layout, so contrast is not checked here. */
export async function violations() {
  const result = await axe.run(document, {
    rules: {
      'color-contrast': { enabled: false },
      'document-title': { enabled: false },
      'html-has-lang': { enabled: false },
    },
  })
  return result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html).join(' | ')}`)
}
