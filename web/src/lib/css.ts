export type TokenType = 'selector' | 'at' | 'property' | 'value' | 'punctuation' | 'comment' | 'space'
export interface Token {
  type: TokenType
  text: string
}

/** Up to the next brace or semicolon that is not in a string, a comment or parentheses. */
const CHUNK =
  /(?:\/\*[\s\S]*?(?:\*\/|$)|"(?:\\[\s\S]|[^"\\])*(?:"|$)|'(?:\\[\s\S]|[^'\\])*(?:'|$)|\((?:"[^"]*"|'[^']*'|[^()"']|\([^()]*\))*\)|\\[\s\S]|[^{};])+/y
const COMMENT = /(\/\*[\s\S]*?(?:\*\/|$))/

/** Splits CSS for colouring. The texts of the tokens joined give the source back, whatever it is. */
export function tokenize(css: string): Token[] {
  const tokens: Token[] = []
  const push = (type: TokenType, text: string) => {
    for (const [i, part] of text.split(COMMENT).entries()) {
      if (!part) continue
      tokens.push({ type: i % 2 ? 'comment' : part.trim() ? type : 'space', text: part })
    }
  }
  let at = 0
  while (at < css.length) {
    CHUNK.lastIndex = at
    const chunk = CHUNK.exec(css)?.[0]
    if (!chunk) {
      push('punctuation', css.charAt(at))
      at++
      continue
    }
    at += chunk.length
    const declaration = /^((?:\s|\/\*[\s\S]*?\*\/)*[\w-]+\s*)(:)([\s\S]*)$/.exec(chunk)
    if (/^\s*@/.test(chunk)) push('at', chunk)
    else if (css.charAt(at) !== '{' && declaration) {
      push('property', declaration[1] ?? '')
      push('punctuation', ':')
      push('value', declaration[3] ?? '')
    } else push('selector', chunk)
  }
  return tokens
}
