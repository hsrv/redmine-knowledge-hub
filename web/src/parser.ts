import type { Attachment, SummaryNavItem } from './types';

export interface TocHeading {
  id: string;
  level: number; // 1, 2, or 3
  text: string;
}

export interface ParsedArticleBody {
  html: string;
  headings: TocHeading[];
  hasTocMacro: boolean;
}

export interface ParseOptions {
  articleMap: Record<number, SummaryNavItem>;
  redmineBaseUrl: string;
  articleMacroMap: Record<string, string>;
  attachments?: Attachment[];
  textFormatting?: 'markdown' | 'textile';
}

export function escapeHtml(str: string): string {
  return str
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function unescapeBasicEntities(str: string): string {
  return str
    .replace(/&amp;/g, '&')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>');
}

function sanitizeHref(raw: string): string {
  const trimmed = raw.trim();
  if (/^(https?:\/\/|mailto:|ghapp:|\/(?!\/)|\?article=|#)/i.test(trimmed)) {
    return trimmed;
  }
  return '#';
}

function sanitizeImageStyle(rawStyle: string | undefined): string {
  if (!rawStyle) return '';
  const allowed: string[] = [];
  for (const decl of rawStyle.split(';')) {
    const m = decl.trim().match(/^(width|max-width|height)\s*:\s*(\d{1,4}(?:px|%))$/i);
    if (m) {
      allowed.push(`${m[1].toLowerCase()}:${m[2].toLowerCase()}`);
    }
  }
  return allowed.length > 0 ? ` style="${allowed.join(';')}"` : '';
}

/**
 * Extract {{collapse(open, close)\n...\n}} blocks safely even when nested {{article(12)}} or
 * {{thumbnail(...)}} macros appear inside the collapse body.
 */
function extractCollapseBlocks(
  input: string,
  collapseBlocks: Array<{ openLabel: string; body: string }>,
): string {
  const startRe = /\{\{\s*collapse(?:\(([^)]*)\))?\s*\n/gi;
  let out = '';
  let cursor = 0;

  while (cursor < input.length) {
    startRe.lastIndex = cursor;
    const m = startRe.exec(input);
    if (!m) {
      out += input.slice(cursor);
      break;
    }
    out += input.slice(cursor, m.index);
    const bodyStart = m.index + m[0].length;
    let depth = 1;
    let i = bodyStart;
    let bodyEnd = -1;

    while (i < input.length - 1) {
      if (input[i] === '{' && input[i + 1] === '{') {
        depth++;
        i += 2;
        continue;
      }
      if (input[i] === '}' && input[i + 1] === '}') {
        depth--;
        if (depth === 0) {
          bodyEnd = i;
          break;
        }
        i += 2;
        continue;
      }
      i++;
    }

    if (bodyEnd < 0) {
      out += input.slice(m.index);
      break;
    }

    const idx = collapseBlocks.length;
    const parts = (m[1] || '詳細を開く').split(',');
    const openLabel = (parts[0] || '詳細を開く').trim();
    collapseBlocks.push({ openLabel, body: input.slice(bodyStart, bodyEnd).trim() });
    out += `\n@@COLLAPSE_${idx}@@\n`;
    cursor = bodyEnd + 2;
  }

  return out;
}

/**
 * Custom zero-dependency Markdown + full Redmine Textile parser with strict XSS escaping,
 * Redmine macros ({{toc}}, {{collapse(...)}}, {{article(xx)}}, {{thumbnail(...)}}),
 * tables, nested lists, 2-project cross-ticket links, UNC path copy chips, and TOC extraction.
 */
export function parseArticleBody(rawInput: string, opts: ParseOptions): ParsedArticleBody {
  const isTextile = opts.textFormatting === 'textile';
  let text = (rawInput || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');

  // 1. Extract code blocks FIRST so macros inside code blocks remain literal.
  const codeBlocks: Array<{ lang: string; code: string }> = [];
  const pushCodeBlock = (lang: string, code: string) => {
    const idx = codeBlocks.length;
    codeBlocks.push({ lang: lang.trim() || 'text', code: code.replace(/^\n/, '').replace(/\n$/, '') });
    return `\n@@CODEBLOCK_${idx}@@\n`;
  };

  // Markdown fenced code blocks
  text = text.replace(/```([a-zA-Z0-9_+-]*)\n([\s\S]*?)```/g, (_m, lang: string, code: string) =>
    pushCodeBlock(lang, code),
  );
  // Redmine Textile <pre><code class="lang">...</code></pre>
  text = text.replace(
    /<pre>\s*<code(?:\s+class=["']?([a-zA-Z0-9_+-]+)["']?)?\s*>([\s\S]*?)<\/code>\s*<\/pre>/gi,
    (_m, lang: string | undefined, code: string) => pushCodeBlock(lang || 'text', code),
  );
  // Plain <pre>...</pre>
  text = text.replace(/<pre>([\s\S]*?)<\/pre>/gi, (_m, code: string) => pushCodeBlock('text', code));

  // Textile bc. / bc.. code blocks
  if (isTextile) {
    text = text.replace(/^bc\.\.\s*\n([\s\S]*?)(?=\n(?:h[1-6]\.|p\.|bq\.|bc\.)|\s*$)/gim, (_m, code: string) =>
      pushCodeBlock('text', code),
    );
    text = text.replace(/^bc\.\s+([\s\S]*?)(?=\n\s*\n|$)/gim, (_m, code: string) =>
      pushCodeBlock('text', code),
    );
  }

  // 2. Detect & strip {{toc}} macro (synced with sidebar TOC)
  let hasTocMacro = false;
  text = text.replace(/\{\{\s*toc\s*\}\}/gi, () => {
    hasTocMacro = true;
    return '';
  });

  // 3. Extract {{collapse(open, close) ... }} blocks into placeholders
  const collapseBlocks: Array<{ openLabel: string; body: string }> = [];
  text = extractCollapseBlocks(text, collapseBlocks);

  const headings: TocHeading[] = [];
  let headingSeq = 0;

  const renderBlockLines = (blockText: string): string => {
    const lines = blockText.split('\n');
    const out: string[] = [];
    const listStack: Array<'ul' | 'ol'> = [];

    const closeAllLists = () => {
      while (listStack.length > 0) {
        out.push(`</${listStack.pop()}>`);
      }
    };

    const syncListDepth = (tag: 'ul' | 'ol', depth: number) => {
      const target = Math.max(1, Math.min(4, depth));
      while (listStack.length > target) {
        out.push(`</${listStack.pop()}>`);
      }
      if (listStack.length === target && listStack[listStack.length - 1] !== tag) {
        out.push(`</${listStack.pop()}>`);
      }
      while (listStack.length < target) {
        out.push(`<${tag}>`);
        listStack.push(tag);
      }
    };

    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const trimmed = line.trim();

      if (trimmed === '') {
        closeAllLists();
        continue;
      }

      // Placeholder: code block
      const codeMatch = trimmed.match(/^@@CODEBLOCK_(\d+)@@$/);
      if (codeMatch) {
        closeAllLists();
        const blk = codeBlocks[Number(codeMatch[1])];
        if (blk) {
          out.push(
            `<div class="kb-codeblock"><div class="kb-codeblock-head"><span class="kb-code-lang">${escapeHtml(blk.lang)}</span><button type="button" class="kb-copy-btn" data-copy-code="${escapeHtml(blk.code)}">コピー</button></div><pre><code>${escapeHtml(blk.code)}</code></pre></div>`,
          );
        }
        continue;
      }

      // Placeholder: collapse block
      const colMatch = trimmed.match(/^@@COLLAPSE_(\d+)@@$/);
      if (colMatch) {
        closeAllLists();
        const col = collapseBlocks[Number(colMatch[1])];
        if (col) {
          const innerHtml = renderBlockLines(col.body);
          out.push(
            `<details class="kb-collapse"><summary>${escapeHtml(col.openLabel)}</summary><div class="kb-collapse-body">${innerHtml}</div></details>`,
          );
        }
        continue;
      }

      // Horizontal rule
      if (/^---+$/.test(trimmed) || (!isTextile && /^\*\*\*+$/.test(trimmed))) {
        closeAllLists();
        out.push('<hr />');
        continue;
      }

      // Headings
      const txHead = trimmed.match(/^h([1-6])\.\s+(.+)$/i);
      const mdHead = !isTextile ? trimmed.match(/^(#{1,6})\s+(.+)$/) : null;
      if (txHead || mdHead) {
        closeAllLists();
        const level = txHead ? Number(txHead[1]) : mdHead![1].length;
        const rawText = (txHead ? txHead[2] : mdHead![2]).trim();
        headingSeq++;
        const hid = `kb-h-${headingSeq}`;
        if (level >= 1 && level <= 3) {
          headings.push({
            id: hid,
            level,
            text: rawText.replace(/`([^`]+)`/g, '$1').replace(/@([^@]+)@/g, '$1'),
          });
        }
        const tag = `h${Math.min(4, Math.max(2, level))}`;
        out.push(`<${tag} id="${hid}">${renderInline(rawText, opts)}</${tag}>`);
        continue;
      }

      // Pipe tables (Textile |_. header | / | cell | or Markdown | a | b |)
      if (trimmed.startsWith('|') && trimmed.endsWith('|') && trimmed.length >= 3) {
        closeAllLists();
        const tableLines: string[] = [];
        while (i < lines.length) {
          const tl = lines[i].trim();
          if (tl.startsWith('|') && tl.endsWith('|') && tl.length >= 3) {
            tableLines.push(tl);
            i++;
          } else {
            break;
          }
        }
        i--;
        out.push(renderTable(tableLines, opts));
        continue;
      }

      // Blockquote: Textile bq. or Markdown >
      const txBq = isTextile ? trimmed.match(/^bq\.\.?\s+(.+)$/i) : null;
      if (txBq) {
        closeAllLists();
        out.push(`<blockquote>${renderInline(txBq[1], opts)}</blockquote>`);
        continue;
      }
      if (trimmed.startsWith('> ')) {
        closeAllLists();
        out.push(`<blockquote>${renderInline(trimmed.slice(2), opts)}</blockquote>`);
        continue;
      }

      // Lists
      if (isTextile) {
        const txUl = trimmed.match(/^(\*{1,4})\s+(.+)$/);
        if (txUl) {
          syncListDepth('ul', txUl[1].length);
          out.push(`<li>${renderInline(txUl[2], opts)}</li>`);
          continue;
        }
        const txOl = trimmed.match(/^(#{1,4})\s+(.+)$/);
        if (txOl) {
          syncListDepth('ol', txOl[1].length);
          out.push(`<li>${renderInline(txOl[2], opts)}</li>`);
          continue;
        }
        // Also support `- ` bullet in Textile articles when users mix it
        const dashUl = line.match(/^(\s*)-\s+(.+)$/);
        if (dashUl) {
          syncListDepth('ul', Math.floor(dashUl[1].length / 2) + 1);
          out.push(`<li>${renderInline(dashUl[2], opts)}</li>`);
          continue;
        }
      } else {
        const ulMatch = line.match(/^(\s*)[-*]\s+(.+)$/);
        if (ulMatch) {
          syncListDepth('ul', Math.floor(ulMatch[1].length / 2) + 1);
          out.push(`<li>${renderInline(ulMatch[2], opts)}</li>`);
          continue;
        }
        const olMatch = line.match(/^(\s*)\d+\.\s+(.+)$/);
        if (olMatch) {
          syncListDepth('ol', Math.floor(olMatch[1].length / 2) + 1);
          out.push(`<li>${renderInline(olMatch[2], opts)}</li>`);
          continue;
        }
      }

      // Paragraph (strip optional Textile p. prefix)
      closeAllLists();
      const paraText = isTextile ? trimmed.replace(/^p\.\s+/i, '') : trimmed;
      out.push(`<p>${renderInline(paraText, opts)}</p>`);
    }

    closeAllLists();
    return out.join('\n');
  };

  return {
    html: renderBlockLines(text),
    headings,
    hasTocMacro,
  };
}

function renderTable(tableLines: string[], opts: ParseOptions): string {
  const splitCells = (line: string): string[] =>
    line
      .slice(1, -1)
      .split('|')
      .map((c) => c.trim());

  const isMdSeparator = (cells: string[]): boolean =>
    cells.length > 0 && cells.every((c) => /^:?-{2,}:?$/.test(c));

  const rows = tableLines.map(splitCells);
  const hasMdHeader = rows.length >= 2 && isMdSeparator(rows[1]);

  let html = '<div class="kb-table-wrap"><table>';
  let bodyStart = 0;

  if (hasMdHeader) {
    html +=
      '<thead><tr>' +
      rows[0].map((c) => `<th>${renderInline(c, opts)}</th>`).join('') +
      '</tr></thead>';
    bodyStart = 2;
  }

  html += '<tbody>';
  for (let r = bodyStart; r < rows.length; r++) {
    const cells = rows[r];
    if (isMdSeparator(cells)) continue;
    html += '<tr>';
    for (const rawCell of cells) {
      if (rawCell.startsWith('_.')) {
        html += `<th>${renderInline(rawCell.slice(2).trim(), opts)}</th>`;
      } else {
        // Strip optional Textile cell alignment prefixes (e.g. "<. ", ">. ", "=. ")
        const cleanCell = rawCell.replace(/^[<>=]\.\s+/, '');
        html += `<td>${renderInline(cleanCell, opts)}</td>`;
      }
    }
    html += '</tr>';
  }
  html += '</tbody></table></div>';
  return html;
}

function sanitizeSpanStyle(rawStyle: string | undefined): string {
  if (!rawStyle) return '';
  const allowed: string[] = [];
  for (const part of rawStyle.split(';')) {
    const idx = part.indexOf(':');
    if (idx < 0) continue;
    const prop = part.slice(0, idx).trim().toLowerCase();
    const val = part.slice(idx + 1).trim();
    if (!val || /url\s*\(|expression|javascript|behavior|@import|[<>"]/i.test(val)) continue;
    if (
      (prop === 'color' || prop === 'background' || prop === 'background-color') &&
      /^(#[0-9a-f]{3,8}|[a-z]{3,20}|rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}(?:\s*,\s*(?:0|1|0?\.\d+))?\s*\))$/i.test(val)
    ) {
      allowed.push(`${prop}:${val}`);
    } else if (prop === 'font-weight' && /^(bold|normal|[1-9]00)$/i.test(val)) {
      allowed.push(`font-weight:${val}`);
    } else if (prop === 'font-size' && /^(\d{1,3}(?:\.\d+)?(?:px|%|em|rem)|small|medium|large|x-large)$/i.test(val)) {
      allowed.push(`font-size:${val}`);
    } else if (prop === 'text-decoration' && /^(underline|line-through|none)$/i.test(val)) {
      allowed.push(`text-decoration:${val}`);
    }
  }
  return allowed.length > 0 ? ` style="${escapeHtml(allowed.join(';'))}"` : '';
}

function normalizeFileUriToUnc(raw: string): string {
  const cleaned = unescapeBasicEntities(raw.trim());
  const rest = cleaned.replace(/^file:/i, '').replace(/^[/\\]+/, '');
  if (!rest) return cleaned;
  let decoded = rest;
  try {
    decoded = decodeURIComponent(rest);
  } catch {
    decoded = rest;
  }
  return '\\\\' + decoded.replace(/\//g, '\\');
}

function renderUncChip(uncPath: string): string {
  const clean = uncPath.trim();
  return `<span class="kb-unc-chip"><code class="kb-unc-text">${clean}</code><button type="button" class="kb-unc-copy" data-copy-unc="${clean}" title="エクスプローラー用にパスをコピー">コピー</button></span>`;
}

function renderInline(raw: string, opts: ParseOptions): string {
  const isTextile = opts.textFormatting === 'textile';
  // Escape HTML first so no raw script/HTML can ever pass through.
  let s = escapeHtml(raw);

  // Use a single token store so generated HTML tags/attributes are never mutated by later passes.
  const tokens: string[] = [];
  const stash = (html: string): string => {
    const idx = tokens.length;
    tokens.push(html);
    return `\u0000T${idx}\u0000`;
  };

  // 0. Textile <notextile>...</notextile> (render inner text literally without Textile parsing)
  if (isTextile) {
    s = s.replace(/&lt;notextile&gt;([\s\S]*?)&lt;\/notextile&gt;/gi, (_m, inner: string) => stash(inner));
  }

  // 1. Inline code spans: Markdown `code` and Textile @code@
  s = s.replace(/`([^`]+)`/g, (_m, code: string) => {
    const trimmed = code.trim();
    if (/^\\\\[^\r\n]+/.test(trimmed)) {
      return stash(renderUncChip(code));
    }
    if (/^file:[/\\]{2,}[^\r\n]+/i.test(trimmed)) {
      return stash(renderUncChip(escapeHtml(normalizeFileUriToUnc(trimmed))));
    }
    return stash(`<code class="kb-inline-code">${code}</code>`);
  });
  if (isTextile) {
    s = s.replace(/(^|[\s(（、。])@([^@\r\n]+)@/g, (_m, pre: string, code: string) => {
      const trimmed = code.trim();
      if (/^\\\\[^\r\n]+/.test(trimmed)) {
        return pre + stash(renderUncChip(code));
      }
      if (/^file:[/\\]{2,}[^\r\n]+/i.test(trimmed)) {
        return pre + stash(renderUncChip(escapeHtml(normalizeFileUriToUnc(trimmed))));
      }
      return pre + stash(`<code class="kb-inline-code">${code}</code>`);
    });
  }

  // 2. Quoted UNC / file: paths ("\\server\share\dir (v2)", "file://server/share/...", 「\\server\share\...」)
  s = s.replace(/&quot;(\\\\[^&<\r\n]+)&quot;/g, (_m, unc: string) => stash(renderUncChip(unc)));
  s = s.replace(/&quot;(file:[/\\]{2,}[^&<\r\n]+)&quot;/gi, (_m, f: string) =>
    stash(renderUncChip(escapeHtml(normalizeFileUriToUnc(f)))),
  );
  s = s.replace(/「(\\\\[^」\r\n]+)」/g, (_m, unc: string) => stash(renderUncChip(unc)));
  s = s.replace(/「(file:[/\\]{2,}[^」\r\n]+)」/gi, (_m, f: string) =>
    stash(renderUncChip(escapeHtml(normalizeFileUriToUnc(f)))),
  );

  // 3. Embedded images: {{thumbnail(...)}}, Markdown ![alt](src), and Textile !{style}filename(alt)!
  const attByName = new Map<string, Attachment>();
  for (const att of opts.attachments || []) {
    attByName.set(att.filename.toLowerCase(), att);
    try {
      attByName.set(decodeURIComponent(att.filename).toLowerCase(), att);
    } catch {
      // ignore malformed URI sequences
    }
  }

  // Redmine {{thumbnail(filename.png, size=300, title=...)}}
  s = s.replace(/\{\{\s*thumbnail\(([^)]+)\)\s*\}\}/gi, (_m, argStr: string) => {
    const parts = unescapeBasicEntities(argStr)
      .split(',')
      .map((p) => p.trim());
    const fname = (parts[0] || '').replace(/^["']|["']$/g, '');
    let sizePx = '';
    let title = fname;
    for (const p of parts.slice(1)) {
      const sm = p.match(/^size\s*=\s*(\d{2,4})$/i);
      if (sm) sizePx = `max-width:${sm[1]}px`;
      const tm = p.match(/^title\s*=\s*(.+)$/i);
      if (tm) title = tm[1].replace(/^["']|["']$/g, '');
    }
    const resolved = resolveImageSrc(fname, attByName);
    if (!resolved) return escapeHtml(fname);
    const styleAttr = sizePx ? ` style="${sizePx}"` : '';
    return stash(
      `<img class="kb-inline-img kb-thumb-img" src="${escapeHtml(resolved)}" alt="${escapeHtml(title)}"${styleAttr} loading="lazy" />`,
    );
  });

  // Markdown ![alt](src)
  s = s.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, (_m, alt: string, rawSrc: string) => {
    const resolved = resolveImageSrc(unescapeBasicEntities(rawSrc), attByName);
    if (!resolved) return alt;
    return stash(
      `<img class="kb-inline-img" src="${escapeHtml(resolved)}" alt="${alt}" loading="lazy" />`,
    );
  });

  // Textile !image.png!, !{width:500px}画像 (1).png!, !>image.png(alt)!
  s = s.replace(
    /!((?:&lt;|&gt;|=)?)(?:\{([^}]*)\})?([^!\r\n]+?\.(?:png|jpg|jpeg|gif|webp|bmp|svg))(?:\(([^)]*)\))?!/gi,
    (_m, _align: string, styleRaw: string | undefined, rawName: string, altRaw: string | undefined) => {
      const cleanName = unescapeBasicEntities(rawName.trim());
      const resolved = resolveImageSrc(cleanName, attByName);
      if (!resolved) return escapeHtml(cleanName);
      const alt = altRaw ? altRaw : escapeHtml(cleanName);
      const styleAttr = sanitizeImageStyle(styleRaw ? unescapeBasicEntities(styleRaw) : undefined);
      return stash(
        `<img class="kb-inline-img" src="${escapeHtml(resolved)}" alt="${alt}"${styleAttr} loading="lazy" />`,
      );
    },
  );

  // 4. Legacy Knowledgebase macro {{article(xx)}}
  s = s.replace(/\{\{\s*article\((\d+)\)\s*\}\}/gi, (_m, artId: string) => {
    const mapped = opts.articleMacroMap?.[artId];
    if (mapped) {
      if (/^\d+$/.test(mapped) && opts.articleMap[Number(mapped)]) {
        const target = opts.articleMap[Number(mapped)];
        return stash(
          `<a class="kb-ticket-link" href="?article=${target.id}" data-article-id="${target.id}">${escapeHtml(target.emoji)} #${target.id} ${escapeHtml(target.subject)}</a>`,
        );
      }
      return stash(
        `<a class="kb-ext-link" href="${escapeHtml(sanitizeHref(mapped))}" target="_blank" rel="noopener noreferrer">旧ナレッジ記事 #${artId}</a>`,
      );
    }
    return stash(
      `<span class="kb-legacy-pill" title="旧 Redmine Knowledgebase 記事参照（config.yaml の article_macro_map でリンク先を設定可能）">📎 旧ナレッジ #${artId}</span>`,
    );
  });

  // 5. Textile links: "label":https://... or "label":/issues/123
  if (isTextile) {
    s = s.replace(
      /&quot;([^&\r\n]+?(?:&(?:amp|lt|gt|#39);[^&\r\n]*)*)&quot;:(https?:\/\/[^\s<)"'）]+|\/[^\s<)"'）]+)/g,
      (_m, label: string, rawHref: string) => {
        const href = unescapeBasicEntities(rawHref).replace(/[.,。、]+$/, '');
        const trailing = unescapeBasicEntities(rawHref).slice(href.length);
        return stash(renderLinkOrInternalTicket(href, label, opts)) + escapeHtml(trailing);
      },
    );
  }

  // 6. Markdown links [text](url)
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+|\/[^\s)]+)\)/g, (_m, label: string, rawHref: string) => {
    const href = unescapeBasicEntities(rawHref);
    return stash(renderLinkOrInternalTicket(href, label, opts));
  });

  // 7. Bare UNC & file: file server paths (avoid swallowing trailing ')' or '）')
  s = s.replace(
    /file:[/\\]{2,}[^\s<>"'、。()（）]+(?:[　][^\s<>"'、。()（）]+)*/gi,
    (fileUri: string) => stash(renderUncChip(escapeHtml(normalizeFileUriToUnc(fileUri)))),
  );
  s = s.replace(
    /(\\\\[^\s<>"'、。()（）]+(?:[　][^\s<>"'、。()（）]+)*)/g,
    (_m, uncPath: string) => stash(renderUncChip(uncPath)),
  );

  // 8. Bare URLs (auto-convert Redmine issue URLs to internal links if in configured projects)
  s = s.replace(/(^|[\s(>（])(https?:\/\/[^\s<)"'）]+)/g, (_m, prefix: string, rawHref: string) => {
    const href = unescapeBasicEntities(rawHref);
    return prefix + stash(renderLinkOrInternalTicket(href, escapeHtml(href), opts));
  });

  // 9. Cross-project ticket references: #1234
  s = s.replace(/(^|[\s(（・/])#(\d{1,7})\b/g, (full, prefix: string, idStr: string) => {
    const id = Number(idStr);
    const nav = opts.articleMap[id];
    if (!nav) return full;
    const badge = nav.projectBadge ? `[${escapeHtml(nav.projectBadge)}] ` : '';
    return (
      prefix +
      stash(
        `<a class="kb-ticket-link" href="?article=${id}" data-article-id="${id}" title="${escapeHtml(nav.subject)}">${escapeHtml(nav.emoji)} #${id} ${badge}${escapeHtml(nav.subject)}</a>`,
      )
    );
  });

  // 10. Text decorations (strictly separated by textFormatting mode)
  if (isTextile) {
    // Textile styled span: %{color:red}赤文字% / %{background:#fef08a;font-weight:bold}強調%
    s = s.replace(/%\{([^}\r\n]+)\}([^%\r\n]+)%/g, (_m, rawStyle: string, body: string) => {
      const styleAttr = sanitizeSpanStyle(unescapeBasicEntities(rawStyle));
      return styleAttr ? `<span${styleAttr}>${body}</span>` : body;
    });
    // Use ASCII alphanumeric lookaround so Japanese inline text ("これは*重要*です") works
    // while English identifiers (foo_bar_baz, cov-build) stay untouched.
    s = s.replace(/(?<![A-Za-z0-9*])\*([^*\s][^*\r\n]*?)\*(?![A-Za-z0-9*])/g, '<strong>$1</strong>');
    s = s.replace(/(?<![A-Za-z0-9_])_([^_\s][^_\r\n]*?)_(?![A-Za-z0-9_])/g, '<em>$1</em>');
    s = s.replace(/(?<![A-Za-z0-9-])-(?!-)([^-\s][^-\r\n]*?)-(?![A-Za-z0-9-])/g, '<del>$1</del>');
    s = s.replace(/(?<![A-Za-z0-9+])\+([^+\s][^+\r\n]*?)\+(?![A-Za-z0-9+])/g, '<ins>$1</ins>');
  } else {
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/(^|\s)\*([^*\s][^*]*?)\*(?=\s|[.,。、]|$)/g, '$1<em>$2</em>');
    s = s.replace(/~~([^~]+)~~/g, '<del>$1</del>');
  }

  // 11. Restore all stashed HTML tokens
  s = s.replace(/\u0000T(\d+)\u0000/g, (_m, idxStr: string) => tokens[Number(idxStr)] || '');

  return s;
}

function resolveImageSrc(src: string, attByName: Map<string, Attachment>): string {
  const clean = src.trim();
  if (!clean) return '';
  const byName = attByName.get(clean.toLowerCase());
  if (byName) return byName.proxyUrl;
  // Also match basename if Redmine path like /attachments/download/12/img.png or sub/img.png was used
  const baseName = clean.split('/').pop();
  if (baseName) {
    const byBase = attByName.get(baseName.toLowerCase());
    if (byBase) return byBase.proxyUrl;
  }
  if (/^\/api\/attachments\//.test(clean)) return clean;
  if (/^https?:\/\//i.test(clean)) return clean;
  // Reject unsafe schemes (javascript:, data:, etc.)
  return '';
}

function renderLinkOrInternalTicket(href: string, labelHtml: string, opts: ParseOptions): string {
  const base = (opts.redmineBaseUrl || '').replace(/\/+$/, '');
  const fullHref = href.startsWith('/') && base ? `${base}${href}` : href;
  if (base && fullHref.startsWith(base + '/issues/')) {
    const m = fullHref.match(/\/issues\/(\d+)/);
    if (m) {
      const id = Number(m[1]);
      if (opts.articleMap[id]) {
        return `<a class="kb-ticket-link" href="?article=${id}" data-article-id="${id}">${labelHtml}</a>`;
      }
    }
  }
  return `<a class="kb-ext-link" href="${escapeHtml(sanitizeHref(fullHref))}" target="_blank" rel="noopener noreferrer">${labelHtml}</a>`;
}
