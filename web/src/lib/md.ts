/**
 * Minimal Markdown renderer for model cards.
 *
 * Hugging Face cards are Markdown with headings, lists, code blocks, tables,
 * links, images and bold text. Pulling in a full parser for that is heavier
 * than the cards themselves, so this renders the constructs that actually
 * appear, in ~200 lines, and escapes everything by default: text goes through
 * esc() before being placed, so a card cannot inject HTML into the app.
 */

export interface MdBlock {
  kind: 'h1' | 'h2' | 'h3' | 'h4' | 'p' | 'ul' | 'ol' | 'code' | 'table' | 'hr' | 'quote'
  // For most blocks: inline-markdown text lines. For code: raw fenced content.
  lines: string[]
  lang?: string
}

export function parseMarkdown(src: string): MdBlock[] {
  const lines = src.replace(/\r\n/g, '\n').split('\n')
  const out: MdBlock[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    // Fenced code
    const fence = line.match(/^```(\w*)\s*$/)
    if (fence) {
      const body: string[] = []
      i++
      while (i < lines.length && !/^```\s*$/.test(lines[i])) {
        body.push(lines[i])
        i++
      }
      i++ // closing fence
      out.push({ kind: 'code', lines: body, lang: fence[1] || undefined })
      continue
    }
    // Heading
    const h = line.match(/^(#{1,4})\s+(.*)$/)
    if (h) {
      out.push({ kind: `h${h[1].length}` as MdBlock['kind'], lines: [h[2]] })
      i++
      continue
    }
    // Horizontal rule
    if (/^\s*(---+|\*\*\*+)\s*$/.test(line)) {
      out.push({ kind: 'hr', lines: [] })
      i++
      continue
    }
    // Table: header row, separator, then rows
    if (line.includes('|') && i + 1 < lines.length && /^\s*\|?[\s:|-]+\|[\s:|-]*$/.test(lines[i + 1])) {
      const rows: string[][] = []
      while (i < lines.length && lines[i].includes('|')) {
        rows.push(splitTableRow(lines[i]))
        i++
      }
      out.push({ kind: 'table', lines: rows.map((r) => JSON.stringify(r)) })
      continue
    }
    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = []
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ''))
        i++
      }
      out.push({ kind: 'ul', lines: items })
      continue
    }
    // Ordered list
    if (/^\s*\d+[.)]\s+/.test(line)) {
      const items: string[] = []
      while (i < lines.length && /^\s*\d+[.)]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+[.)]\s+/, ''))
        i++
      }
      out.push({ kind: 'ol', lines: items })
      continue
    }
    // Quote
    if (/^>\s?/.test(line)) {
      const items: string[] = []
      while (i < lines.length && /^>\s?/.test(lines[i])) {
        items.push(lines[i].replace(/^>\s?/, ''))
        i++
      }
      out.push({ kind: 'quote', lines: items })
      continue
    }
    // Blank line separates paragraphs
    if (/^\s*$/.test(line)) {
      i++
      continue
    }
    // Paragraph: consecutive non-blank, non-structural lines
    const para: string[] = []
    while (
      i < lines.length &&
      !/^\s*$/.test(lines[i]) &&
      !/^```/.test(lines[i]) &&
      !/^#{1,4}\s/.test(lines[i]) &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+[.)]\s+/.test(lines[i]) &&
      !/^>/.test(lines[i])
    ) {
      para.push(lines[i])
      i++
    }
    if (para.length) out.push({ kind: 'p', lines: para })
  }
  return out
}

function splitTableRow(line: string): string[] {
  return line
    .replace(/^\s*\|/, '')
    .replace(/\|\s*$/, '')
    .split('|')
    .map((c) => c.trim())
}

/** Escapes HTML special characters. */
function esc(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

/** Renders inline markdown (bold, italics, code, links, images) to safe HTML. */
export function inlineMd(s: string): string {
  let out = esc(s)
  // Images first: ![alt](src) — src is restricted to http(s) so javascript:
  // URLs cannot smuggle through.
  out = out.replace(/!\[([^\]]*)\]\((https?:\/\/[^)\s]+)\)/g, (_m, alt, src) =>
    `<img src="${src}" alt="${alt}" loading="lazy" style="max-width:100%;border-radius:8px" />`,
  )
  // Links [text](url)
  out = out.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, (_m, text, href) =>
    `<a href="${href}" target="_blank" rel="noopener noreferrer">${text}</a>`,
  )
  // Inline code
  out = out.replace(/`([^`]+)`/g, '<code>$1</code>')
  // Bold then italics
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  out = out.replace(/(^|\W)\*([^*\s][^*]*)\*/g, '$1<em>$2</em>')
  return out
}

/** Renders a parsed document to an HTML string. The caller inserts it with
 *  dangerouslySetInnerHTML on a container styled by .md-body. */
export function renderMarkdown(src: string): string {
  const blocks = parseMarkdown(src)
  const parts: string[] = []
  for (const b of blocks) {
    switch (b.kind) {
      case 'h1':
        parts.push(`<h1>${inlineMd(b.lines[0])}</h1>`)
        break
      case 'h2':
        parts.push(`<h2>${inlineMd(b.lines[0])}</h2>`)
        break
      case 'h3':
        parts.push(`<h3>${inlineMd(b.lines[0])}</h3>`)
        break
      case 'h4':
        parts.push(`<h4>${inlineMd(b.lines[0])}</h4>`)
        break
      case 'hr':
        parts.push('<hr />')
        break
      case 'code':
        parts.push(
          `<pre class="md-code${b.lang ? ` lang-${esc(b.lang)}` : ''}"><code>${esc(b.lines.join('\n'))}</code></pre>`,
        )
        break
      case 'ul':
        parts.push(`<ul>${b.lines.map((li) => `<li>${inlineMd(li)}</li>`).join('')}</ul>`)
        break
      case 'ol':
        parts.push(`<ol>${b.lines.map((li) => `<li>${inlineMd(li)}</li>`).join('')}</ol>`)
        break
      case 'quote':
        parts.push(`<blockquote>${b.lines.map((l) => inlineMd(l)).join('<br />')}</blockquote>`)
        break
      case 'table': {
        const rows = b.lines.map((l) => JSON.parse(l) as string[])
        if (rows.length < 2) break
        const head = rows[0]
        const body = rows.slice(1)
        parts.push(
          `<table><thead><tr>${head.map((c) => `<th>${inlineMd(c)}</th>`).join('')}</tr></thead>` +
            `<tbody>${body.map((r) => `<tr>${head.map((_, ci) => `<td>${inlineMd(r[ci] ?? '')}</td>`).join('')}</tr>`).join('')}</tbody></table>`,
        )
        break
      }
      default:
        parts.push(`<p>${b.lines.map((l) => inlineMd(l)).join('<br />')}</p>`)
    }
  }
  return parts.join('\n')
}
