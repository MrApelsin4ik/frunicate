function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (character) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  })[character]!)
}

// Match the original text. Markup emitted for a token is never parsed as Markdown.
const inline = /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|`([^`]+)`|\*\*([^*]+)\*\*|(?<!\*)\*([^*\n]+)\*(?!\*)|(?<!_)_([^_\n]+)_(?!_)|\|\|([^|]+)\|\||\n/g

export function renderMarkdown(text: string, revealed = false): string {
  let html = ''
  let offset = 0
  for (const match of text.matchAll(inline)) {
    html += escapeHtml(text.slice(offset, match.index))
    const [token, label, url, code, bold, italic, underscore, spoiler] = match
    if (label !== undefined) {
      html += `<a href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer">${escapeHtml(label)}</a>`
    } else if (code !== undefined) html += `<code>${escapeHtml(code)}</code>`
    else if (bold !== undefined) html += `<strong>${escapeHtml(bold)}</strong>`
    else if (italic !== undefined || underscore !== undefined) html += `<em>${escapeHtml(italic ?? underscore)}</em>`
    else if (spoiler !== undefined) html += `<span class="spoiler${revealed ? ' revealed' : ''}">${escapeHtml(spoiler)}</span>`
    else html += '<br>'
    offset = match.index + token.length
  }
  return html + escapeHtml(text.slice(offset))
}
