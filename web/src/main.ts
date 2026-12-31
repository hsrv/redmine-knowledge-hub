import './style.css';
import {
  addComment,
  buildCopilotDeepLink,
  checkDuplicates,
  createArticle,
  fetchArticleDetail,
  fetchBoard,
  refreshCache,
  resolveAppPath,
  setArchived,
  testApiConnection,
  toggleFavoriteAPI,
  toggleHelpful,
} from './api';
import { icons } from './icons';
import { escapeHtml, parseArticleBody, type TocHeading } from './parser';
import type { PdfSlideController } from './pdfViewer';
import type { Article, ArticleDetail, BoardData, SimilarCandidate, SummaryNavItem } from './types';

type TabKey = 'latest' | 'favorites' | 'sos' | 'summary';
type SpotlightTabKey = 'used' | 'refreshed' | 'views';
type ScopeFilter = 'all' | 'routine' | 'knowledge';
type SortKey = 'updated' | 'helpful' | 'views';

interface AppState {
  board: BoardData | null;
  loading: boolean;
  error: string | null;
  viewMode: 'top' | 'search' | 'dashboard';
  activeTab: TabKey;
  spotlightTab: SpotlightTabKey;
  searchQuery: string;
  advScope: ScopeFilter;
  advType: string;
  advSort: SortKey;
  advStaleOnly: boolean;
  dashMetric: 'users' | 'views' | 'activities' | 'helpful';
  includeArchived: boolean;
  selectedArticleId: number | null;
  articleDetail: ArticleDetail | null;
  detailLoading: boolean;
  activePdfAttachmentId: number | null;
  modal: 'none' | 'sos' | 'skills';
  sosInitialSubject: string;
  createMenuOpen: boolean;
  mcpTestStatus: { ok: boolean; message: string } | null;
  toastMessage: string | null;
}

const state: AppState = {
  board: null,
  loading: true,
  error: null,
  viewMode: 'top',
  activeTab: 'latest',
  spotlightTab: 'used',
  searchQuery: '',
  advScope: 'all',
  advType: '',
  advSort: 'updated',
  advStaleOnly: false,
  dashMetric: 'activities',
  includeArchived: false,
  selectedArticleId: null,
  articleDetail: null,
  detailLoading: false,
  activePdfAttachmentId: null,
  modal: 'none',
  sosInitialSubject: '',
  createMenuOpen: false,
  mcpTestStatus: null,
  toastMessage: null,
};

let pdfController: PdfSlideController | null = null;
let tocObserver: IntersectionObserver | null = null;
let toastTimer: number | null = null;
let searchDebounceTimer: number | null = null;
let advSearchDebounceTimer: number | null = null;
let isComposingSearch = false;
let shellMounted = false;
let savedListScrollY = 0;
let articleReqSeq = 0;
let searchDropdownOpen = false;
let searchDropdownIndex = -1;
let searchDropdownHits: Article[] = [];

function showToast(msg: string) {
  state.toastMessage = msg;
  renderToast();
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    state.toastMessage = null;
    renderToast();
  }, 2600);
}

function renderToast() {
  const existing = document.getElementById('kb-toast');
  if (!state.toastMessage) {
    existing?.remove();
    return;
  }
  const el = existing || document.createElement('div');
  el.id = 'kb-toast';
  el.className = 'toast';
  el.textContent = state.toastMessage;
  if (!existing) document.body.appendChild(el);
}

function syncStateFromURL() {
  const params = new URLSearchParams(window.location.search);
  const artStr = params.get('article');
  state.selectedArticleId = artStr && /^\d+$/.test(artStr) ? Number(artStr) : null;
  const view = params.get('view');
  state.viewMode = view === 'search' ? 'search' : view === 'dashboard' ? 'dashboard' : 'top';
  const tab = params.get('tab') as TabKey | null;
  if (tab && ['latest', 'favorites', 'sos', 'summary'].includes(tab)) {
    state.activeTab = tab;
  }
  state.searchQuery = params.get('q') || '';
  const scope = params.get('scope') as ScopeFilter | null;
  state.advScope = scope && ['all', 'routine', 'knowledge'].includes(scope) ? scope : 'all';
  state.advType = params.get('type') || '';
  const sort = params.get('sort') as SortKey | null;
  state.advSort = sort && ['updated', 'helpful', 'views'].includes(sort) ? sort : 'updated';
  state.advStaleOnly = params.get('stale') === '1';
  state.includeArchived = params.get('archived') === '1';
}

function pushURLState(replace = false) {
  const params = new URLSearchParams();
  if (state.selectedArticleId) {
    params.set('article', String(state.selectedArticleId));
  } else if (state.viewMode === 'dashboard') {
    params.set('view', 'dashboard');
  } else if (state.viewMode === 'search') {
    params.set('view', 'search');
    if (state.searchQuery) params.set('q', state.searchQuery);
    if (state.advScope !== 'all') params.set('scope', state.advScope);
    if (state.advType) params.set('type', state.advType);
    if (state.advSort !== 'updated') params.set('sort', state.advSort);
    if (state.advStaleOnly) params.set('stale', '1');
    if (state.includeArchived) params.set('archived', '1');
  } else {
    if (state.activeTab !== 'latest') params.set('tab', state.activeTab);
    if (state.searchQuery) params.set('q', state.searchQuery);
    if (state.includeArchived) params.set('archived', '1');
  }
  const qs = params.toString();
  const nextUrl = qs ? `${window.location.pathname}?${qs}` : window.location.pathname;
  if (window.location.pathname + window.location.search !== nextUrl) {
    if (replace) {
      window.history.replaceState({}, '', nextUrl);
    } else {
      window.history.pushState({}, '', nextUrl);
    }
  }
}

function updateDocumentTitle() {
  const baseTitle = state.board?.config.title || '社内ナレッジベース';
  if (state.selectedArticleId && state.articleDetail) {
    document.title = `${state.articleDetail.article.subject} - ${baseTitle}`;
  } else if (state.viewMode === 'search') {
    document.title = `詳細検索 - ${baseTitle}`;
  } else if (state.viewMode === 'dashboard') {
    document.title = `ダッシュボード - ${baseTitle}`;
  } else {
    document.title = baseTitle;
  }
}

function bindArticleNavigation(root: ParentNode) {
  root.querySelectorAll('[data-article-id]').forEach((el) => {
    el.addEventListener('click', (e) => {
      const me = e as MouseEvent;
      if (me.metaKey || me.ctrlKey || me.shiftKey || me.altKey || me.button !== 0) {
        return;
      }
      e.preventDefault();
      const id = Number(el.getAttribute('data-article-id'));
      if (id > 0) void openArticle(id, true);
    });
  });

  root.querySelectorAll('[data-card-article-id]').forEach((card) => {
    card.addEventListener('click', (e) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest('a, button')) return;
      const id = Number(card.getAttribute('data-card-article-id'));
      if (id <= 0) return;
      const me = e as MouseEvent;
      if (me.metaKey || me.ctrlKey || me.shiftKey) {
        window.open(`?article=${id}`, '_blank', 'noopener');
        return;
      }
      void openArticle(id, true);
    });
  });
}

async function loadBoard() {
  state.loading = true;
  state.error = null;
  renderAll();
  try {
    state.board = await fetchBoard();
    document.title = state.board.config.title;
    state.loading = false;
    renderAll();
    if (state.selectedArticleId) {
      await openArticle(state.selectedArticleId, false);
    }
  } catch (err) {
    state.loading = false;
    state.error = err instanceof Error ? err.message : String(err);
    renderAll();
  }
}

async function openArticle(id: number, pushUrl = true) {
  if (!state.selectedArticleId) {
    savedListScrollY = window.scrollY || 0;
  }
  const reqSeq = ++articleReqSeq;
  cleanupDetailWidgets();
  closeSearchDropdown();
  state.selectedArticleId = id;
  state.detailLoading = true;
  state.articleDetail = null;
  state.activePdfAttachmentId = null;
  state.createMenuOpen = false;
  if (pushUrl) pushURLState();
  renderMainOnly();

  try {
    const detail = await fetchArticleDetail(id);
    if (reqSeq !== articleReqSeq || state.selectedArticleId !== id) {
      return;
    }
    state.articleDetail = detail;
    const firstPdf = detail.article.attachments?.find((a) => a.isPdf);
    state.activePdfAttachmentId = firstPdf ? firstPdf.id : null;
    if (state.board) {
      const idx = state.board.articles.findIndex((a) => a.id === id);
      if (idx >= 0) {
        state.board.articles[idx].viewCount = detail.article.viewCount;
      }
    }
    state.detailLoading = false;
    renderMainOnly();
    window.scrollTo({ top: 0, behavior: 'smooth' });
  } catch (err) {
    if (reqSeq !== articleReqSeq || state.selectedArticleId !== id) {
      return;
    }
    state.detailLoading = false;
    showToast(`記事 #${id} の取得に失敗しました: ${err instanceof Error ? err.message : String(err)}`);
    state.selectedArticleId = null;
    if (pushUrl) pushURLState();
    renderMainOnly();
  }
}

function closeArticle() {
  articleReqSeq++;
  cleanupDetailWidgets();
  state.selectedArticleId = null;
  state.articleDetail = null;
  state.activePdfAttachmentId = null;
  pushURLState();
  renderMainOnly();
  window.scrollTo({ top: savedListScrollY, behavior: 'auto' });
}

function cleanupDetailWidgets() {
  if (pdfController) {
    pdfController.destroy();
    pdfController = null;
  }
  if (tocObserver) {
    tocObserver.disconnect();
    tocObserver = null;
  }
}

function getFavoritesSet(): Set<number> {
  return new Set(state.board?.favorites || []);
}

function getFilteredArticles(): Article[] {
  if (!state.board) return [];
  const q = state.searchQuery.trim().toLowerCase();
  const terms = q ? q.split(/\s+/).filter(Boolean) : [];
  const favs = getFavoritesSet();

  if (state.viewMode === 'search') {
    const matched = state.board.articles.filter((a) => {
      if (!state.includeArchived && a.archived) return false;
      if (state.advScope === 'routine' && !a.isRoutine) return false;
      if (state.advScope === 'knowledge' && a.isRoutine) return false;
      if (state.advType && a.kbType !== state.advType) return false;
      if (state.advStaleOnly && !a.isStaleByAge) return false;
      if (terms.length > 0) {
        const hay = `#${a.id} ${a.id} ${a.subject} ${a.description} ${a.author} ${a.projectLabel} ${a.kbType}`.toLowerCase();
        return terms.every((term) => hay.includes(term));
      }
      return true;
    });
    if (state.advSort === 'helpful') {
      return [...matched].sort((a, b) => b.helpfulCount - a.helpfulCount || b.updatedOn.localeCompare(a.updatedOn));
    }
    if (state.advSort === 'views') {
      return [...matched].sort((a, b) => b.viewCount - a.viewCount || b.updatedOn.localeCompare(a.updatedOn));
    }
    return matched;
  }

  const filtered = state.board.articles.filter((a) => {
    if (!state.includeArchived && a.archived) return false;

    if (terms.length > 0) {
      const hay = `#${a.id} ${a.id} ${a.subject} ${a.description} ${a.author} ${a.projectLabel} ${a.kbType}`.toLowerCase();
      return terms.every((term) => hay.includes(term));
    }

    switch (state.activeTab) {
      case 'latest':
        return !a.isRoutine;
      case 'favorites':
        return favs.has(a.id);
      case 'sos':
        return a.kbType === '困りごと';
      case 'summary':
        return a.isSummary;
    }
  });

  if (terms.length === 0 && state.activeTab === 'sos') {
    return [...filtered].sort((a, b) => {
      const aResolved = a.statusKind === 'resolved' ? 1 : 0;
      const bResolved = b.statusKind === 'resolved' ? 1 : 0;
      if (aResolved !== bResolved) return aResolved - bResolved;
      return b.updatedOn.localeCompare(a.updatedOn);
    });
  }
  return filtered;
}

function formatDate(iso: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return `${d.getFullYear()}/${String(d.getMonth() + 1).padStart(2, '0')}/${String(d.getDate()).padStart(2, '0')}`;
}

function formatShortDate(iso: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(5, 10);
  return `${String(d.getMonth() + 1).padStart(2, '0')}/${String(d.getDate()).padStart(2, '0')}`;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function truncateLabel(s: string, maxChars: number): string {
  const chars = Array.from(s);
  return chars.length > maxChars ? `${chars.slice(0, maxChars).join('')}…` : s;
}

function renderCommentBody(rawNotes: string, board: BoardData): string {
  const tokenRe = /(https?:\/\/[^\s<>"')]+|file:[/\\]{2,}[^\s<>"'）)]+|\\\\[^\s\\<>"']+\\[^\s<>"']+|#\d{2,7})/gi;
  const parts: string[] = [];
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = tokenRe.exec(rawNotes)) !== null) {
    if (match.index > lastIndex) {
      parts.push(escapeHtml(rawNotes.slice(lastIndex, match.index)));
    }
    const tok = match[0];
    if (tok.startsWith('http://') || tok.startsWith('https://')) {
      const clean = tok.replace(/[.,;:!?)]+$/, '');
      const trail = tok.slice(clean.length);
      parts.push(
        `<a href="${escapeHtml(clean)}" target="_blank" rel="noopener noreferrer">${escapeHtml(clean)}</a>${escapeHtml(trail)}`,
      );
    } else if (/^file:[/\\]{2,}/i.test(tok)) {
      const rest = tok.replace(/^file:/i, '').replace(/^[/\\]+/, '');
      let decoded = rest;
      try {
        decoded = decodeURIComponent(rest);
      } catch {
        decoded = rest;
      }
      const unc = '\\\\' + decoded.replace(/\//g, '\\');
      parts.push(
        `<button type="button" class="unc-chip" data-copy-unc="${escapeHtml(unc)}" title="クリックで共有パスをコピー">${escapeHtml(unc)}</button>`,
      );
    } else if (tok.startsWith('\\\\')) {
      parts.push(
        `<button type="button" class="unc-chip" data-copy-unc="${escapeHtml(tok)}" title="クリックで共有パスをコピー">${escapeHtml(tok)}</button>`,
      );
    } else if (tok.startsWith('#')) {
      const id = Number(tok.slice(1));
      const known = board.articleMap?.[id];
      if (known) {
        parts.push(
          `<a href="?article=${id}" data-article-id="${id}" title="${escapeHtml(known.subject)}">#${id}</a>`,
        );
      } else if (board.config.redmineBaseUrl) {
        const base = board.config.redmineBaseUrl.replace(/\/+$/, '');
        parts.push(
          `<a href="${escapeHtml(`${base}/issues/${id}`)}" target="_blank" rel="noopener noreferrer">#${id}</a>`,
        );
      } else {
        parts.push(escapeHtml(tok));
      }
    }
    lastIndex = tokenRe.lastIndex;
  }
  if (lastIndex < rawNotes.length) {
    parts.push(escapeHtml(rawNotes.slice(lastIndex)));
  }
  return parts.join('');
}

function highlightArticleBodyTerms(query: string) {
  const container = document.querySelector('.article-content');
  if (!container) return;
  const terms = query
    .trim()
    .split(/\s+/)
    .filter((t) => t.length >= 2);
  if (terms.length === 0) return;

  const pattern = terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
  let re: RegExp;
  try {
    re = new RegExp(`(${pattern})`, 'gi');
  } catch {
    return;
  }

  const walker = document.createTreeWalker(container, NodeFilter.SHOW_TEXT);
  const textNodes: Text[] = [];
  let node: Node | null;
  while ((node = walker.nextNode())) {
    const parent = node.parentElement;
    if (!parent || parent.closest('pre, code, script, style, mark, button')) continue;
    if (node.nodeValue && re.test(node.nodeValue)) {
      re.lastIndex = 0;
      textNodes.push(node as Text);
    }
  }

  let firstMark: HTMLElement | null = null;
  for (const textNode of textNodes) {
    const text = textNode.nodeValue || '';
    const frag = document.createDocumentFragment();
    let lastIdx = 0;
    re.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = re.exec(text)) !== null) {
      if (m.index > lastIdx) {
        frag.appendChild(document.createTextNode(text.slice(lastIdx, m.index)));
      }
      const mark = document.createElement('mark');
      mark.className = 'kb-body-mark';
      mark.textContent = m[0];
      if (!firstMark) firstMark = mark;
      frag.appendChild(mark);
      lastIdx = re.lastIndex;
    }
    if (lastIdx < text.length) {
      frag.appendChild(document.createTextNode(text.slice(lastIdx)));
    }
    textNode.parentNode?.replaceChild(frag, textNode);
  }
  if (firstMark && !window.location.hash) {
    firstMark.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }
}

function closeImageLightbox(): boolean {
  const existing = document.getElementById('kb-lightbox');
  if (!existing) return false;
  existing.remove();
  return true;
}

function openImageLightbox(src: string, alt: string) {
  closeImageLightbox();
  const backdrop = document.createElement('div');
  backdrop.id = 'kb-lightbox';
  backdrop.className = 'lightbox-backdrop';
  backdrop.setAttribute('role', 'dialog');
  backdrop.setAttribute('aria-modal', 'true');
  backdrop.setAttribute('aria-label', alt || '画像プレビュー');
  backdrop.innerHTML = `
    <button type="button" class="lightbox-close" aria-label="閉じる">✕</button>
    <img class="lightbox-img" src="${escapeHtml(src)}" alt="${escapeHtml(alt)}" />
  `;
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop || (e.target as HTMLElement).classList.contains('lightbox-close')) {
      closeImageLightbox();
    }
  });
  document.body.appendChild(backdrop);
}

function bindArticleLightbox() {
  document
    .querySelectorAll<HTMLImageElement>('.article-content img')
    .forEach((img) => {
      img.style.cursor = 'zoom-in';
      img.addEventListener('click', (e) => {
        e.preventDefault();
        openImageLightbox(img.currentSrc || img.src, img.alt || '');
      });
    });
}

function closeSearchDropdown(): boolean {
  const dd = document.getElementById('kb-search-dropdown');
  if (!dd || !searchDropdownOpen) return false;
  dd.hidden = true;
  dd.innerHTML = '';
  searchDropdownOpen = false;
  searchDropdownIndex = -1;
  searchDropdownHits = [];
  return true;
}

function renderSearchDropdown() {
  const dd = document.getElementById('kb-search-dropdown');
  if (!dd || !state.board) return;
  const q = state.searchQuery.trim();
  if (!q) {
    closeSearchDropdown();
    return;
  }
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean);
  const allMatches = state.board.articles.filter((a) => {
    if (!state.includeArchived && a.archived) return false;
    const hay = `#${a.id} ${a.id} ${a.subject} ${a.description} ${a.author} ${a.projectLabel} ${a.kbType}`.toLowerCase();
    return terms.every((t) => hay.includes(t));
  });
  searchDropdownHits = allMatches.slice(0, 7);
  searchDropdownIndex = searchDropdownHits.length > 0 ? 0 : -1;
  searchDropdownOpen = true;

  dd.innerHTML = `
    ${
      searchDropdownHits.length > 0
        ? searchDropdownHits
            .map(
              (a, i) => `
          <a class="search-dd-item ${i === searchDropdownIndex ? 'is-selected' : ''}" href="?article=${a.id}" data-dd-idx="${i}" data-article-id="${a.id}" role="option" aria-selected="${i === searchDropdownIndex}">
            <span class="search-dd-emoji" aria-hidden="true">${escapeHtml(a.emoji)}</span>
            <span class="search-dd-body">
              <span class="search-dd-title">${highlightText(a.subject, q)}</span>
              <span class="search-dd-meta tabular">#${a.id} · ${escapeHtml(a.kbType)} · ${escapeHtml(a.author)}</span>
            </span>
          </a>
        `,
            )
            .join('')
        : `<div class="search-dd-empty">「${escapeHtml(q)}」に一致する記事はありません</div>`
    }
    <button type="button" class="search-dd-footer" data-dd-open-adv>
      ${icons.search()} 詳細検索で全 ${allMatches.length} 件を見る
    </button>
  `;
  dd.hidden = false;

  dd.querySelectorAll<HTMLAnchorElement>('[data-article-id]').forEach((el) => {
    el.addEventListener('click', (e) => {
      e.preventDefault();
      const id = Number(el.getAttribute('data-article-id'));
      closeSearchDropdown();
      if (id > 0) void openArticle(id, true);
    });
  });
  dd.querySelector('[data-dd-open-adv]')?.addEventListener('click', () => {
    closeSearchDropdown();
    cleanupDetailWidgets();
    state.selectedArticleId = null;
    state.articleDetail = null;
    state.viewMode = 'search';
    pushURLState();
    renderMainOnly();
  });
}

function updateSearchDropdownSelection() {
  const dd = document.getElementById('kb-search-dropdown');
  if (!dd) return;
  dd.querySelectorAll<HTMLElement>('[data-dd-idx]').forEach((el) => {
    const idx = Number(el.getAttribute('data-dd-idx'));
    const sel = idx === searchDropdownIndex;
    el.classList.toggle('is-selected', sel);
    el.setAttribute('aria-selected', String(sel));
  });
}

function highlightText(raw: string, query: string): string {
  const escaped = escapeHtml(raw);
  const terms = query
    .trim()
    .split(/\s+/)
    .filter((t) => t.length >= 1);
  if (terms.length === 0) return escaped;
  const pattern = terms.map((t) => escapeHtml(t).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
  try {
    return escaped.replace(new RegExp(`(${pattern})`, 'gi'), '<mark>$1</mark>');
  } catch {
    return escaped;
  }
}

function buildSearchSnippet(desc: string, query: string): string {
  const terms = query
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);
  if (terms.length === 0) return '';
  const plain = desc
    .replace(/\{\{[^}]+\}\}/g, ' ')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/[#*`>\r\n]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
  const lower = plain.toLowerCase();
  let matchIdx = -1;
  for (const t of terms) {
    const idx = lower.indexOf(t);
    if (idx >= 0) {
      matchIdx = idx;
      break;
    }
  }
  if (matchIdx < 0) return '';
  const start = Math.max(0, matchIdx - 28);
  const end = Math.min(plain.length, matchIdx + 95);
  const slice = (start > 0 ? '…' : '') + plain.slice(start, end) + (end < plain.length ? '…' : '');
  return highlightText(slice, query);
}

function buildRedmineNewIssueUrl(board: BoardData | null): string {
  const base = board?.config.redmineBaseUrl?.replace(/\/+$/, '') || '';
  if (!base) return '';
  const defaultProj = board?.projects.find((p) => !p.isRoutine) || board?.projects[0];
  return defaultProj ? `${base}/projects/${encodeURIComponent(defaultProj.id)}/issues/new` : `${base}/issues/new`;
}

function renderCreateMenuList(board: BoardData | null): string {
  if (!state.createMenuOpen) return '';
  const cfg = board?.config;
  const copilotSubmitHref = cfg
    ? buildCopilotDeepLink(
        cfg.copilot,
        '社内ナレッジ投稿スキル（kb-submit）を使って新しいナレッジ記事を下書きしたいです。重複確認を行い、使用中の記法に合わせてまとめてください。',
        cfg.copilot.submitAgent,
      )
    : '#';
  const redmineNewHref = buildRedmineNewIssueUrl(board);
  return `<div class="action-menu-list" role="menu">
    <a class="action-menu-item" href="${escapeHtml(copilotSubmitHref)}" role="menuitem">
      ${icons.sparkles()} Copilot で記事を書く・更新する
    </a>
    <button type="button" class="action-menu-item" data-open-modal="sos" role="menuitem">
      ${icons.helpCircle()} 困りごと（SOS）を投稿
    </button>
    ${
      redmineNewHref
        ? `<a class="action-menu-item" href="${escapeHtml(redmineNewHref)}" target="_blank" rel="noopener noreferrer" role="menuitem">
            ${icons.externalLink()} Redmine で直接起票する
          </a>`
        : ''
    }
    <div class="action-menu-divider" role="separator"></div>
    <button type="button" class="action-menu-item" data-open-modal="skills" role="menuitem">
      ${icons.puzzle()} Copilot スキル設定
    </button>
  </div>`;
}

const THEME_STORAGE_KEY = 'kb_theme';

function getCurrentTheme(): 'light' | 'dark' {
  const attr = document.documentElement.getAttribute('data-theme');
  if (attr === 'dark' || attr === 'light') return attr;
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

function applyTheme(theme: 'light' | 'dark', persist = false): void {
  document.documentElement.setAttribute('data-theme', theme);
  if (persist) {
    try {
      localStorage.setItem(THEME_STORAGE_KEY, theme);
    } catch {
      // ignore storage errors
    }
  }
  const btn = document.querySelector<HTMLButtonElement>('.site-header [data-toggle-theme]');
  if (btn) {
    btn.innerHTML = theme === 'dark' ? icons.sun() : icons.moon();
    btn.title = theme === 'dark' ? 'ライトモードに切替' : 'ダークモードに切替';
    btn.setAttribute('aria-label', btn.title);
  }
}

function initTheme(): void {
  try {
    const saved = localStorage.getItem(THEME_STORAGE_KEY);
    if (saved === 'dark' || saved === 'light') {
      applyTheme(saved, false);
      return;
    }
  } catch {
    // ignore
  }
  applyTheme(getCurrentTheme(), false);
}

initTheme();

function renderHeader(): string {
  const cfg = state.board?.config;
  const title = cfg?.title || '社内ナレッジベース';
  const copilotSearchHref = cfg
    ? buildCopilotDeepLink(
        cfg.copilot,
        state.searchQuery
          ? `社内ナレッジ（kb-search）を使って「${state.searchQuery}」について2プロジェクト横断で調べて教えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。`
          : '社内ナレッジ（kb-search）を使って質問に答えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。',
        cfg.copilot.searchAgent,
      )
    : '#';

  return `
    <header class="site-header">
      <div class="header-inner">
        <button type="button" class="brand" data-go-home>
          <span class="brand-mark">K</span>
          <span class="brand-title">${escapeHtml(title)}${cfg?.demoMode ? '<span class="demo-tag">Demo</span>' : ''}</span>
        </button>

        <div class="header-search">
          <span class="search-icon">${icons.search()}</span>
          <input
            id="kb-search-input"
            class="search-input"
            type="search"
            placeholder="記事を検索 (/)"
            autocomplete="off"
            value="${escapeHtml(state.searchQuery)}"
          />
          <a id="kb-copilot-search-link" class="search-copilot-link" href="${escapeHtml(copilotSearchHref)}" title="GitHub Copilot App で自然言語検索">
            ${icons.sparkles()} Copilot
          </a>
          <div id="kb-search-dropdown" class="search-dropdown" role="listbox" hidden></div>
        </div>

        <nav class="header-nav" aria-label="メイン操作">
          <button type="button" class="nav-link-btn" data-open-search>詳細検索</button>
          <button type="button" class="nav-link-btn" data-open-dashboard>ダッシュボード</button>
          <button type="button" class="nav-link-btn" data-toggle-theme title="${getCurrentTheme() === 'dark' ? 'ライトモードに切替' : 'ダークモードに切替'}" aria-label="テーマ切替">${getCurrentTheme() === 'dark' ? icons.sun() : icons.moon()}</button>
          <button type="button" class="nav-link-btn" data-refresh title="最新情報を取得">${icons.refresh()}</button>
          ${state.board ? `<span class="user-label">${escapeHtml(state.board.currentUser)}</span>` : ''}
          <div class="action-menu">
            <button type="button" class="btn btn-primary" data-toggle-create-menu aria-expanded="${state.createMenuOpen ? 'true' : 'false'}">
              ${icons.plus()} 投稿する ${icons.chevronDown()}
            </button>
            <div id="kb-create-menu-slot">
              ${renderCreateMenuList(state.board)}
            </div>
          </div>
        </nav>
      </div>
    </header>
  `;
}

function badgeIconForCode(code: string): string {
  switch (code) {
    case 'E':
      return icons.edit();
    case 'R':
      return icons.refresh();
    case 'C':
      return icons.bookOpen();
    case 'G':
      return icons.thumbsUp();
    case 'T':
      return icons.star(false);
    case 'S':
      return icons.messageCircle();
    default:
      return icons.thumbsUp();
  }
}

function renderSpotlightTabBody(board: BoardData): string {
  const { recentlyUsed, recentlyRefreshed, mostViewed } = board.spotlight;
  let items: Article[] = recentlyUsed;
  let emptyText = 'まだ記録がありません';
  let metaFn: (a: Article) => string = (a) =>
    a.recentHelpful30d && a.recentHelpful30d > 0
      ? `${icons.thumbsUp()} 今月 ${a.recentHelpful30d}人`
      : `${icons.thumbsUp()} ${a.helpfulCount}`;
  let showRank = true;

  if (state.spotlightTab === 'refreshed') {
    items = recentlyRefreshed;
    emptyText = '直近30日の改訂はありません';
    metaFn = (a) =>
      a.isRoutine ? `定型 · ${formatShortDate(a.updatedOn)}` : `${formatShortDate(a.updatedOn)} 改訂`;
    showRank = false;
  } else if (state.spotlightTab === 'views') {
    items = mostViewed;
    emptyText = '閲覧データがまだありません';
    metaFn = (a) => `${icons.eye()} ${a.viewCount}`;
    showRank = true;
  }

  if (!items || items.length === 0) {
    return `<p class="spotlight-empty">${emptyText}</p>`;
  }

  return `<ul class="spotlight-list">${items
    .map(
      (a, idx) => `
      <li>
        <a class="spotlight-link" href="?article=${a.id}" data-article-id="${a.id}">
          ${
            showRank
              ? `<span class="spotlight-rank tabular">${idx + 1}</span>`
              : `<span class="spotlight-emoji" aria-hidden="true">${escapeHtml(a.emoji)}</span>`
          }
          <span class="spotlight-link-body">
            <span class="spotlight-link-title">${escapeHtml(a.subject)}</span>
            <span class="spotlight-meta tabular">${metaFn(a)}</span>
          </span>
        </a>
      </li>`,
    )
    .join('')}</ul>`;
}

function renderSpotlightSidebar(board: BoardData): string {
  const openSos = board.spotlight.openSos || [];
  const totalOpenSos = board.articles.filter(
    (a) => !a.archived && a.kbType === '困りごと' && a.statusKind !== 'resolved',
  ).length;

  return `
    <aside class="top-sidebar" aria-label="今月のスポットライト">
      <section class="sidebar-block">
        <div class="sidebar-head-row">
          <h2 class="sidebar-heading">今月のスポットライト</h2>
        </div>

        <div class="spotlight-tabs" role="tablist" aria-label="スポットライト切替">
          <button type="button" class="spotlight-tab ${state.spotlightTab === 'used' ? 'active' : ''}" data-spotlight-tab="used" role="tab" aria-selected="${state.spotlightTab === 'used'}">役に立った</button>
          <button type="button" class="spotlight-tab ${state.spotlightTab === 'refreshed' ? 'active' : ''}" data-spotlight-tab="refreshed" role="tab" aria-selected="${state.spotlightTab === 'refreshed'}">改訂・定型</button>
          <button type="button" class="spotlight-tab ${state.spotlightTab === 'views' ? 'active' : ''}" data-spotlight-tab="views" role="tab" aria-selected="${state.spotlightTab === 'views'}">よく見られた</button>
        </div>

        <div id="kb-spotlight-panel">${renderSpotlightTabBody(board)}</div>
      </section>

      <section class="sidebar-block ${openSos.length > 0 ? 'sidebar-block-sos' : ''}" aria-label="回答待ちの困りごと">
        <div class="sidebar-head-row">
          <h2 class="sidebar-heading">回答待ちの困りごと</h2>
          ${
            totalOpenSos > 0
              ? `<button type="button" class="sidebar-more-link tabular" data-tab="sos">${totalOpenSos}件を見る</button>`
              : ''
          }
        </div>
        ${
          openSos.length > 0
            ? `<ul class="spotlight-list">${openSos
                .map(
                  (a) => `
                  <li>
                    <a class="spotlight-link" href="?article=${a.id}" data-article-id="${a.id}">
                      <span class="spotlight-sos-dot" aria-hidden="true"></span>
                      <span class="spotlight-link-body">
                        <span class="spotlight-link-title">${escapeHtml(a.subject)}</span>
                        <span class="spotlight-meta tabular">${escapeHtml(a.author)} · ${formatShortDate(a.updatedOn)}</span>
                      </span>
                    </a>
                  </li>`,
                )
                .join('')}</ul>`
            : `<p class="spotlight-empty">現在、回答待ちの困りごとはありません。</p>`
        }
      </section>
    </aside>
  `;
}

function countUniqueSummaryItems(a: Article): number {
  if (!a.isSummary) return 0;
  const seen = new Set<number>();
  for (const id of [...(a.childIds || []), ...(a.manualSummaryIds || [])]) {
    if (id !== a.id) seen.add(id);
  }
  return seen.size;
}

function renderArticleCard(a: Article): string {
  const metaParts: string[] = [];
  if (a.isSummary) {
    metaParts.push(`まとめ (${countUniqueSummaryItems(a)})`);
  } else if (a.kbType) {
    metaParts.push(escapeHtml(a.kbType));
  }
  const isFav = getFavoritesSet().has(a.id);
  const titleHtml = state.searchQuery ? highlightText(a.subject, state.searchQuery) : escapeHtml(a.subject);
  const snippetHtml = state.searchQuery ? buildSearchSnippet(a.description, state.searchQuery) : '';

  return `
    <article class="article-card ${a.archived ? 'archived' : ''}" data-card-article-id="${a.id}">
      <div class="row-emoji" aria-hidden="true">${escapeHtml(a.emoji)}</div>
      <div class="row-body">
        <h3 class="row-title"><a class="row-title-link" href="?article=${a.id}" data-article-id="${a.id}">${titleHtml}</a></h3>
        ${snippetHtml ? `<p class="search-snippet">${snippetHtml}</p>` : ''}
        <div class="row-meta">
          <div class="row-meta-left">
            ${a.projectBadge ? `<button type="button" class="routine-badge" data-filter-routine title="詳細検索で定型業務のみ表示">${escapeHtml(a.projectBadge)}</button>` : ''}
            ${a.kbType === '困りごと' && a.statusKind === 'resolved' ? `<span class="status-text-ok">解決済み</span>` : ''}
            ${a.kbType === '困りごと' && a.statusKind !== 'resolved' ? `<span class="status-text-warn">回答待ち</span>` : ''}
            ${a.archived ? `<span>アーカイブ</span>` : ''}
            <span>${metaParts.join(' · ')}</span>
          </div>
        </div>
        <div class="row-meta" style="margin-top:auto;padding-top:4px">
          <div class="row-meta-left">
            <span>${escapeHtml(a.author)}</span>
            <span class="tabular">${formatDate(a.updatedOn)}</span>
          </div>
          <div class="card-stats tabular">
            ${isFav ? `<span class="stat-item" style="color:#d97706" title="お気に入り">${icons.star(true)}</span>` : ''}
            <span class="stat-item" title="役に立った">${icons.thumbsUp()} ${a.helpfulCount}</span>
            <span class="stat-item" title="アクセス数">${icons.eye()} ${a.viewCount}</span>
            ${a.attachmentCount > 0 ? `<span class="stat-item" title="添付ファイル">${icons.paperclip()} ${a.attachmentCount}</span>` : ''}
          </div>
        </div>
      </div>
    </article>
  `;
}

function renderArticleRow(a: Article, isSearchResult = false): string {
  const metaParts: string[] = [];
  if (a.isSummary) {
    metaParts.push(`まとめ (${countUniqueSummaryItems(a)})`);
  } else if (a.kbType) {
    metaParts.push(escapeHtml(a.kbType));
  }

  const isFav = getFavoritesSet().has(a.id);
  const titleHtml = state.searchQuery ? highlightText(a.subject, state.searchQuery) : escapeHtml(a.subject);
  const snippetHtml = state.searchQuery
    ? buildSearchSnippet(a.description, state.searchQuery)
    : escapeHtml(a.excerpt);

  return `
    <article class="article-row ${a.archived ? 'archived' : ''}" data-card-article-id="${a.id}">
      <div class="row-emoji" aria-hidden="true">${escapeHtml(a.emoji)}</div>
      <div class="row-body">
        <h3 class="row-title"><a class="row-title-link" href="?article=${a.id}" data-article-id="${a.id}">${titleHtml}</a></h3>
        ${snippetHtml ? `<p class="${state.searchQuery ? 'search-snippet' : 'row-excerpt'}">${snippetHtml}</p>` : ''}
        <div class="row-meta">
          <div class="row-meta-left">
            ${a.projectBadge ? `<button type="button" class="routine-badge" data-filter-routine title="詳細検索で定型業務のみ表示">${escapeHtml(a.projectBadge)}</button>` : ''}
            ${a.kbType === '困りごと' && a.statusKind === 'resolved' ? `<span class="status-text-ok">解決済み</span>` : ''}
            ${a.kbType === '困りごと' && a.statusKind !== 'resolved' ? `<span class="status-text-warn">回答待ち</span>` : ''}
            ${a.archived ? `<span>アーカイブ</span>` : ''}
            ${isSearchResult ? `<span class="tabular">#${a.id}</span>` : ''}
            <span>${metaParts.join(' · ')}</span>
            <span>${escapeHtml(a.author)}</span>
            <span class="tabular">${formatDate(a.updatedOn)}</span>
          </div>
          <div class="card-stats tabular">
            ${isFav ? `<span class="stat-item" style="color:#d97706" title="お気に入り">${icons.star(true)}</span>` : ''}
            <span class="stat-item" title="役に立った">${icons.thumbsUp()} ${a.helpfulCount}</span>
            <span class="stat-item" title="アクセス数">${icons.eye()} ${a.viewCount}</span>
            ${a.attachmentCount > 0 ? `<span class="stat-item" title="添付ファイル">${icons.paperclip()} ${a.attachmentCount}</span>` : ''}
          </div>
        </div>
      </div>
    </article>
  `;
}

function renderDashboardView(board: BoardData): string {
  const d = board.dashboard;
  const trends = d.monthlyTrends || [];
  const curMonth = trends.length > 0 ? trends[trends.length - 1] : null;
  const prevMonth = trends.length > 1 ? trends[trends.length - 2] : null;

  const metricMeta: Record<
    AppState['dashMetric'],
    { title: string; unit: string; value: (m: BoardData['dashboard']['monthlyTrends'][number]) => number }
  > = {
    users: { title: '月別 参加人数（執筆・更新・コメント・役に立った）', unit: '人', value: (m) => m.activeUsers },
    views: { title: '月別 閲覧数（PV）', unit: 'PV', value: (m) => m.views || 0 },
    activities: { title: '月別 活動件数（新規・更新・コメント）', unit: '件', value: (m) => m.activities },
    helpful: { title: '月別 役に立った数', unit: '回', value: (m) => m.helpful || 0 },
  };
  const activeMeta = metricMeta[state.dashMetric] || metricMeta.activities;
  const maxTrend = Math.max(1, ...trends.map((m) => activeMeta.value(m)));

  const formatDelta = (cur: number, prev: number | null, unit: string): string => {
    if (prev === null) return '集計初月';
    const diff = cur - prev;
    if (diff > 0) return `<span class="dash-delta-up">先月比 +${diff}${unit}</span>`;
    if (diff < 0) return `<span class="dash-delta-down">先月比 ${diff}${unit}</span>`;
    return `<span class="dash-delta-flat">先月比 ±0${unit}</span>`;
  };

  const curUsers = curMonth ? curMonth.activeUsers : d.activeUsers30d;
  const prevUsers = prevMonth ? prevMonth.activeUsers : null;
  const curViews = curMonth ? curMonth.views || 0 : d.views30d;
  const prevViews = prevMonth ? prevMonth.views || 0 : null;
  const curActivities = curMonth ? curMonth.activities : d.monthlyFlow30d;
  const prevActivities = prevMonth ? prevMonth.activities : null;
  const curHelpful = curMonth ? curMonth.helpful || 0 : d.helpful30d;
  const prevHelpful = prevMonth ? prevMonth.helpful || 0 : null;

  const renderBadgeCard = (b: BoardData['dashboard']['myBadges'][number]) => {
    const span = Math.max(1, b.nextTarget - b.prevTarget);
    const pct = Math.min(100, Math.round(((b.count - b.prevTarget) / span) * 100));
    const remain = Math.max(1, b.nextTarget - b.count);
    const nextLv = b.level + 1;
    const bestNote = b.bestLevel > b.level ? ` · 最高 Lv.${b.bestLevel}` : '';

    return `
      <div class="badge-level-item ${b.level === 0 ? 'is-lv0' : ''}">
        <span class="badge-medal" aria-hidden="true">${badgeIconForCode(b.code)}</span>
        <div class="badge-level-body">
          <div class="badge-level-head">
            <span class="badge-level-title">${escapeHtml(b.label)} <span class="badge-role-ja">${escapeHtml(b.condition)}</span></span>
            <span class="badge-lv-pill tabular ${b.level === 0 ? 'lv-0' : ''}">Lv.${b.level}</span>
          </div>
          <div class="progress-track"><div class="progress-fill" style="width:${pct}%"></div></div>
          <div class="badge-level-foot">
            <span class="tabular">あと <strong>${remain}</strong> で Lv.${nextLv}${bestNote}</span>
            <span class="tabular">${b.count} / ${b.nextTarget}</span>
          </div>
        </div>
      </div>
    `;
  };

  const allBadgesLv0 = d.myBadges.every((b) => b.level === 0);
  const showUserMapHint = allBadgesLv0 && (d.recentLevelUps.length > 0 || d.activeUsers30d > 0);

  const beforeAfterHtml = d.beforeAfter
    ? `<details class="dash-section dash-compare-details" aria-label="Redmine 時代との比較">
        <summary class="dash-compare-summary">
          <span class="dash-compare-title">導入前（Redmine 単独）vs 導入後（月平均）</span>
          <span class="dash-compare-right">
            <span class="dash-compare-note tabular">基準月：${escapeHtml(d.beforeAfter.launchMonth)}（前 ${d.beforeAfter.before.months}ヶ月 / 後 ${d.beforeAfter.after.months}ヶ月）</span>
            <span class="dash-compare-cue"></span>
          </span>
        </summary>
        <div class="dash-compare-grid">
          <div class="dash-compare-item">
            <div class="dash-kpi-label">月間 活動件数</div>
            <div class="dash-compare-vals tabular">
              <span class="dash-compare-before">${d.beforeAfter.before.avgActivities}件</span>
              <span class="dash-compare-arrow">→</span>
              <strong class="dash-compare-after">${d.beforeAfter.after.avgActivities}件</strong>
            </div>
          </div>
          <div class="dash-compare-item">
            <div class="dash-kpi-label">月間 参加人数</div>
            <div class="dash-compare-vals tabular">
              <span class="dash-compare-before">${d.beforeAfter.before.avgActiveUsers}人</span>
              <span class="dash-compare-arrow">→</span>
              <strong class="dash-compare-after">${d.beforeAfter.after.avgActiveUsers}人</strong>
            </div>
          </div>
          <div class="dash-compare-item">
            <div class="dash-kpi-label">月間 困りごと解決</div>
            <div class="dash-compare-vals tabular">
              <span class="dash-compare-before">${d.beforeAfter.before.avgResolvedSos}件</span>
              <span class="dash-compare-arrow">→</span>
              <strong class="dash-compare-after">${d.beforeAfter.after.avgResolvedSos}件</strong>
            </div>
          </div>
        </div>
      </details>`
    : '';

  const levelUpGroups: Array<{
    code: string;
    label: string;
    people: Array<{ author: string; level: number }>;
  }> = [];
  for (const lu of d.recentLevelUps) {
    let grp = levelUpGroups.find((g) => g.code === lu.code);
    if (!grp) {
      grp = { code: lu.code, label: lu.label, people: [] };
      levelUpGroups.push(grp);
    }
    grp.people.push({ author: lu.author, level: lu.level });
  }

  const colCount = Math.max(1, trends.length);
  const curMonthLabel = curMonth ? curMonth.label : '今月';

  return `
    <main class="container">
      <div class="detail-topbar">
        <button type="button" class="btn btn-ghost" data-go-home>${icons.chevronLeft()} TOP に戻る</button>
        ${d.statsSince ? `<span class="season-tag tabular">集計開始：${escapeHtml(d.statsSince)}〜</span>` : ''}
      </div>

      <div class="dash-bottom-grid" style="margin-top:0;margin-bottom:20px">
        <section class="dash-section">
          <div class="dash-badge-head-row">
            <h2 class="dash-section-title" style="margin:0">あなたのバッジ（${escapeHtml(board.currentUser)}）</h2>
            <span class="season-tag" title="バッジは上期（4〜9月）・下期（10〜3月）ごとに集計し、歴代最高レベルを保持します">${escapeHtml(d.seasonLabel)}</span>
          </div>
          ${
            showUserMapHint
              ? `<p class="dash-user-hint" title="管理者は config.yaml の redmine.user_login_map でアカウント紐づけを設定できます">※ 現在は ${escapeHtml(board.currentUser)} として表示中です。ご自身の執筆・回答実績が表示されない場合は、管理者にアカウント紐づけをご依頼ください。</p>`
              : ''
          }
          <div class="badge-level-grid">
            ${d.myBadges.map(renderBadgeCard).join('')}
          </div>
        </section>

        <section class="dash-section">
          <h2 class="dash-section-title">今週のレベルアップ</h2>
          ${
            levelUpGroups.length > 0
              ? `<div class="levelup-groups">
                  ${levelUpGroups
                    .map(
                      (grp) => `
                    <div class="levelup-group">
                      <div class="levelup-group-head">
                        <span class="badge-medal badge-medal-sm" aria-hidden="true">${badgeIconForCode(grp.code)}</span>
                        <span>${escapeHtml(grp.label)}</span>
                      </div>
                      <div class="levelup-people">
                        ${grp.people
                          .map(
                            (p) =>
                              `<span class="levelup-person">${escapeHtml(p.author)} <span class="levelup-person-lv tabular">Lv.${p.level}</span></span>`,
                          )
                          .join('')}
                      </div>
                    </div>
                  `,
                    )
                    .join('')}
                </div>`
              : `<p class="spotlight-empty">今週のレベルアップはまだありません。</p>`
          }
        </section>
      </div>

      <div class="dash-group-head">
        <h2 class="dash-group-title">チームの利用状況（${escapeHtml(curMonthLabel)}）</h2>
        <span class="dash-group-hint">カードをクリックすると下の月別推移グラフが切り替わります</span>
      </div>

      <section class="dash-kpi-grid" aria-label="チーム利用状況 KPI">
        <button type="button" class="dash-kpi ${state.dashMetric === 'users' ? 'active' : ''}" data-dash-metric="users" aria-pressed="${state.dashMetric === 'users'}">
          <div class="dash-kpi-top">
            <span class="dash-kpi-label">参加人数（今月）</span>
            <span class="dash-kpi-cue">${state.dashMetric === 'users' ? 'グラフ表示中' : 'グラフを見る'}</span>
          </div>
          <div class="dash-kpi-value tabular">${curUsers}人</div>
          <div class="dash-kpi-sub tabular">${formatDelta(curUsers, prevUsers, '人')}</div>
        </button>
        <button type="button" class="dash-kpi ${state.dashMetric === 'views' ? 'active' : ''}" data-dash-metric="views" aria-pressed="${state.dashMetric === 'views'}">
          <div class="dash-kpi-top">
            <span class="dash-kpi-label">閲覧数（今月）</span>
            <span class="dash-kpi-cue">${state.dashMetric === 'views' ? 'グラフ表示中' : 'グラフを見る'}</span>
          </div>
          <div class="dash-kpi-value tabular">${curViews} PV</div>
          <div class="dash-kpi-sub tabular">${formatDelta(curViews, prevViews, ' PV')} · 累計 ${d.totalViews}</div>
        </button>
        <button type="button" class="dash-kpi ${state.dashMetric === 'activities' ? 'active' : ''}" data-dash-metric="activities" aria-pressed="${state.dashMetric === 'activities'}">
          <div class="dash-kpi-top">
            <span class="dash-kpi-label">活動件数（今月）</span>
            <span class="dash-kpi-cue">${state.dashMetric === 'activities' ? 'グラフ表示中' : 'グラフを見る'}</span>
          </div>
          <div class="dash-kpi-value tabular">${curActivities}件</div>
          <div class="dash-kpi-sub tabular">${formatDelta(curActivities, prevActivities, '件')}</div>
        </button>
        <button type="button" class="dash-kpi ${state.dashMetric === 'helpful' ? 'active' : ''}" data-dash-metric="helpful" aria-pressed="${state.dashMetric === 'helpful'}">
          <div class="dash-kpi-top">
            <span class="dash-kpi-label">役に立った（今月）</span>
            <span class="dash-kpi-cue">${state.dashMetric === 'helpful' ? 'グラフ表示中' : 'グラフを見る'}</span>
          </div>
          <div class="dash-kpi-value tabular">${curHelpful}回</div>
          <div class="dash-kpi-sub tabular">${formatDelta(curHelpful, prevHelpful, '回')} · 累計 ${d.totalHelpful}</div>
        </button>
      </section>

      <section class="dash-section">
        <h2 class="dash-section-title">${activeMeta.title}（直近 ${colCount} ヶ月）</h2>
        <div class="trend-chart" style="grid-template-columns:repeat(${colCount}, minmax(0, 1fr))">
          ${trends
            .map((m, idx) => {
              const val = activeMeta.value(m);
              const barHeightPx = val > 0 ? Math.max(10, Math.round((val / maxTrend) * 114)) : 0;
              const isCur = idx === trends.length - 1;
              return `
                <div class="trend-col" title="${escapeHtml(m.month)}: 活動${m.activities}件 / 参加${m.activeUsers}人 / 閲覧${m.views || 0}PV / 役に立った${m.helpful || 0}回">
                  <div class="trend-bar-wrap">
                    <span class="trend-val tabular ${val === 0 ? 'is-zero' : ''}">${val}${activeMeta.unit}</span>
                    ${val > 0 ? `<div class="trend-bar ${isCur ? 'is-current' : ''}" style="height:${barHeightPx}px"></div>` : ''}
                  </div>
                </div>
              `;
            })
            .join('')}
        </div>
        <div class="trend-labels-row" style="grid-template-columns:repeat(${colCount}, minmax(0, 1fr))">
          ${trends.map((m, idx) => `<span class="trend-month">${escapeHtml(m.label)}${idx === trends.length - 1 ? '（今月）' : ''}</span>`).join('')}
        </div>
      </section>

      ${beforeAfterHtml}
    </main>
  `;
}

function renderAdvResultsMarkup(board: BoardData, filtered: Article[]): string {
  const copilotZeroHref = buildCopilotDeepLink(
    board.config.copilot,
    `社内ナレッジサイトで「${state.searchQuery}」を検索しましたが0件でした。kb-search で2プロジェクト横断で調べてください。`,
    board.config.copilot.searchAgent,
  );
  if (filtered.length > 0) {
    return `<div class="article-list-sheet">${filtered.map((a) => renderArticleRow(a, true)).join('')}</div>`;
  }
  return `<div class="empty-state">
    <p style="font-weight:700;color:var(--text);margin-top:0">条件に一致する記事がありません</p>
    <div style="display:flex;gap:10px;justify-content:center;flex-wrap:wrap;margin-top:14px">
      ${state.searchQuery ? `<a class="btn btn-primary" href="${escapeHtml(copilotZeroHref)}">${icons.sparkles()} Copilot に聞く</a>` : ''}
      <button type="button" class="btn" data-open-modal="sos" data-prefill-sos="1">${icons.helpCircle()} 困りごとを投稿</button>
      <button type="button" class="btn btn-ghost" data-clear-filters>条件をリセット</button>
    </div>
  </div>`;
}

function hasActiveAdvFilters(): boolean {
  return Boolean(
    state.searchQuery.trim() ||
      state.advScope !== 'all' ||
      state.advType ||
      state.advSort !== 'updated' ||
      state.advStaleOnly ||
      state.includeArchived,
  );
}

function buildCopilotSearchPrompt(query: string): string {
  return query.trim()
    ? `社内ナレッジ（kb-search）を使って「${query.trim()}」について2プロジェクト横断で調べて教えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。`
    : '社内ナレッジ（kb-search）を使って質問に答えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。';
}

function renderAdvancedSearchView(board: BoardData): string {
  const filtered = getFilteredArticles();
  const types = ['手順書', '業務メモ', '困りごと', 'まとめ'];
  const hasFilters = hasActiveAdvFilters();
  const copilotAdvHref = buildCopilotDeepLink(
    board.config.copilot,
    buildCopilotSearchPrompt(state.searchQuery),
    board.config.copilot.searchAgent,
  );

  return `
    <main class="container">
      <div class="adv-search-shell">
      <div class="detail-topbar">
        <button type="button" class="btn btn-ghost" data-go-home>${icons.chevronLeft()} TOP に戻る</button>
      </div>

      <section class="adv-search-panel" aria-label="詳細検索条件">
        <div class="adv-field">
          <label for="adv-query">キーワード</label>
          <div class="adv-query-row">
            <input
              id="adv-query"
              class="form-input"
              type="search"
              placeholder="タイトル・本文・作成者・#チケット番号で2プロジェクト横断検索"
              value="${escapeHtml(state.searchQuery)}"
            />
            <a id="kb-adv-copilot-link" class="btn" href="${escapeHtml(copilotAdvHref)}" title="GitHub Copilot App で自然言語検索">
              ${icons.sparkles()} Copilot で検索
            </a>
          </div>
        </div>
        <div class="adv-search-grid adv-search-grid-2">
          <div class="adv-field">
            <label for="adv-scope">対象プロジェクト</label>
            <select id="adv-scope" class="filter-select">
              <option value="all" ${state.advScope === 'all' ? 'selected' : ''}>すべて（横断）</option>
              <option value="routine" ${state.advScope === 'routine' ? 'selected' : ''}>定型業務の手順書のみ</option>
              <option value="knowledge" ${state.advScope === 'knowledge' ? 'selected' : ''}>ナレッジのみ（定型除く）</option>
            </select>
          </div>
          <div class="adv-field">
            <label for="adv-type">記事種別</label>
            <select id="adv-type" class="filter-select">
              <option value="">すべての種別</option>
              ${types
                .map(
                  (t) =>
                    `<option value="${escapeHtml(t)}" ${state.advType === t ? 'selected' : ''}>${escapeHtml(t)}</option>`,
                )
                .join('')}
            </select>
          </div>
        </div>
        <div class="adv-checks">
          <label class="toggle-label">
            <input type="checkbox" id="adv-stale-only" ${state.advStaleOnly ? 'checked' : ''} />
            1年以上未更新のみ
          </label>
          <label class="toggle-label">
            <input type="checkbox" id="toggle-archived" ${state.includeArchived ? 'checked' : ''} />
            アーカイブを含む
          </label>
          <button type="button" class="btn btn-ghost" id="kb-adv-clear-btn" data-clear-filters style="margin-left:auto${hasFilters ? '' : ';display:none'}">条件をリセット</button>
        </div>
      </section>

      <div class="adv-results-bar">
        <span style="font-size:var(--text-sm);color:var(--text-muted)">該当件数：<strong id="kb-adv-count" class="tabular">${filtered.length}</strong>件</span>
        <div class="adv-sort-inline">
          <label for="adv-sort" style="font-size:var(--text-sm);color:var(--text-muted)">並び順</label>
          <select id="adv-sort" class="filter-select">
            <option value="updated" ${state.advSort === 'updated' ? 'selected' : ''}>更新が新しい順</option>
            <option value="helpful" ${state.advSort === 'helpful' ? 'selected' : ''}>役に立った順</option>
            <option value="views" ${state.advSort === 'views' ? 'selected' : ''}>アクセス数順</option>
          </select>
        </div>
      </div>

      <div id="kb-adv-results">${renderAdvResultsMarkup(board, filtered)}</div>
      </div>
    </main>
  `;
}

function renderTopListRegion(board: BoardData): string {
  const filtered = getFilteredArticles();
  const copilotZeroHref = buildCopilotDeepLink(
    board.config.copilot,
    `社内ナレッジサイトで「${state.searchQuery}」を検索しましたが0件でした。kb-search で表記揺れを含めて2プロジェクト横断で調べてください。`,
    board.config.copilot.searchAgent,
  );
  return `
    ${
      state.searchQuery
        ? `<p style="font-size:var(--text-sm);color:var(--text-muted);margin:0 0 14px 0">
            「<strong>${escapeHtml(state.searchQuery)}</strong>」の全プロジェクト横断検索結果：<strong class="tabular">${filtered.length}</strong>件
            （<button type="button" class="btn btn-ghost" data-open-search style="padding:2px 6px">詳細検索で絞り込む</button>）
          </p>`
        : ''
    }

    ${
      filtered.length > 0
        ? `<div class="article-grid">${filtered.map(renderArticleCard).join('')}</div>`
        : `<div class="empty-state">
            <p style="font-weight:700;color:var(--text);margin-top:0">${state.activeTab === 'favorites' && !state.searchQuery ? 'お気に入り登録した記事はまだありません' : '条件に一致する記事がありません'}</p>
            <p style="font-size:var(--text-sm)">${state.activeTab === 'favorites' && !state.searchQuery ? 'よく使う定型手順書や記事を開いて「お気に入り」を押すと、PC・ブラウザ間で同期してここに並びます。' : '検索語を変えるか、詳細検索・Copilot をお試しください。'}</p>
            <div style="display:flex;gap:10px;justify-content:center;flex-wrap:wrap;margin-top:14px">
              ${state.searchQuery ? `<a class="btn btn-primary" href="${escapeHtml(copilotZeroHref)}">${icons.sparkles()} Copilot に聞く</a>` : ''}
              <button type="button" class="btn" data-open-modal="sos" data-prefill-sos="1">${icons.helpCircle()} 困りごとを投稿</button>
              ${state.searchQuery ? `<button type="button" class="btn btn-ghost" data-clear-filters>検索をリセット</button>` : ''}
            </div>
          </div>`
    }
  `;
}

function updateTopListPartial() {
  if (!state.board) return;
  const region = document.getElementById('kb-list-region');
  if (!region) {
    renderMainOnly();
    return;
  }
  region.innerHTML = renderTopListRegion(state.board);
  document.querySelectorAll('.tabs [data-tab]').forEach((btn) => {
    const tab = btn.getAttribute('data-tab');
    btn.classList.toggle('active', !state.searchQuery && tab === state.activeTab);
  });
  bindArticleNavigation(region);
  region.querySelectorAll('[data-open-search]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.viewMode = 'search';
      pushURLState();
      renderMainOnly();
      (document.getElementById('adv-query') as HTMLInputElement | null)?.focus();
    });
  });
  region.querySelectorAll('[data-filter-routine]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      state.viewMode = 'search';
      state.advScope = 'routine';
      pushURLState();
      renderMainOnly();
    });
  });
  region.querySelectorAll('[data-open-modal]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const modalType = (btn.getAttribute('data-open-modal') as 'sos' | 'skills') || 'none';
      state.sosInitialSubject =
        modalType === 'sos' && btn.getAttribute('data-prefill-sos') === '1'
          ? state.searchQuery.trim()
          : '';
      state.modal = modalType;
      state.mcpTestStatus = null;
      renderModalOnly();
    });
  });
  region.querySelector('[data-clear-filters]')?.addEventListener('click', () => {
    state.searchQuery = '';
    const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
    if (inp) inp.value = '';
    pushURLState(true);
    updateTopListPartial();
    updateHeaderCopilotLink();
  });
}

function renderListView(board: BoardData): string {
  const activeArticles = board.articles.filter((a) => state.includeArchived || !a.archived);
  const favs = getFavoritesSet();
  const counts = {
    latest: activeArticles.filter((a) => !a.isRoutine).length,
    favorites: activeArticles.filter((a) => favs.has(a.id)).length,
    sos: activeArticles.filter((a) => a.kbType === '困りごと' && a.statusKind !== 'resolved').length,
    summary: activeArticles.filter((a) => a.isSummary).length,
  };

  return `
    <main class="container">
      <div class="top-layout">
        <div>
          <div class="workspace-bar">
            <div class="tabs" role="tablist">
              <button type="button" class="tab-btn ${state.activeTab === 'latest' && !state.searchQuery ? 'active' : ''}" data-tab="latest" role="tab">
                新着ナレッジ <span class="tab-count tabular">${counts.latest}</span>
              </button>
              <button type="button" class="tab-btn ${state.activeTab === 'favorites' && !state.searchQuery ? 'active' : ''}" data-tab="favorites" role="tab">
                お気に入り <span class="tab-count tabular">${counts.favorites}</span>
              </button>
              <button type="button" class="tab-btn ${state.activeTab === 'sos' && !state.searchQuery ? 'active' : ''}" data-tab="sos" role="tab">
                困りごと <span class="tab-count tabular" title="未解決の困りごと件数">${counts.sos}</span>
              </button>
              <button type="button" class="tab-btn ${state.activeTab === 'summary' && !state.searchQuery ? 'active' : ''}" data-tab="summary" role="tab">
                まとめ <span class="tab-count tabular">${counts.summary}</span>
              </button>
            </div>
          </div>

          <div id="kb-list-region">${renderTopListRegion(board)}</div>
        </div>

        ${renderSpotlightSidebar(board)}
      </div>
    </main>
  `;
}

function renderSummaryOutlineCard(
  summaryId: number,
  summaryTitle: string,
  summaryEmoji: string,
  steps: SummaryNavItem[],
  currentArticleId: number,
): string {
  return `
    <section class="summary-outline-card" aria-label="関連ナレッジ">
      <div class="summary-outline-head">
        <a href="?article=${summaryId}" data-article-id="${summaryId}">${escapeHtml(summaryEmoji)} ${escapeHtml(truncateLabel(summaryTitle, 18))}</a>
        <span class="tabular" style="color:var(--text-muted)">${steps.length}件</span>
      </div>
      <ul class="summary-outline-list">
        ${steps
          .map((st) => {
            const isCurr = st.id === currentArticleId;
            return `
            <li class="summary-outline-item ${isCurr ? 'current' : ''}">
              <a class="summary-outline-link" href="?article=${st.id}" data-article-id="${st.id}">
                <span aria-hidden="true">${escapeHtml(st.emoji)}</span>
                <span>${escapeHtml(st.subject)}</span>
              </a>
            </li>
          `;
          })
          .join('')}
      </ul>
    </section>
  `;
}

function renderDetailView(board: BoardData): { html: string; headings: TocHeading[] } {
  if (state.detailLoading || !state.articleDetail) {
    const preview = board.articles.find((x) => x.id === state.selectedArticleId);
    if (preview) {
      return {
        headings: [],
        html: `
          <main class="container">
            <div class="detail-topbar">
              <button type="button" class="btn btn-ghost" data-back-list>${icons.chevronLeft()} 一覧に戻る</button>
            </div>
            <div class="detail-layout">
              <aside class="detail-action-rail" aria-hidden="true">
                <div class="rail-item"><div class="rail-btn skeleton-circle"></div></div>
                <div class="rail-item"><div class="rail-btn skeleton-circle"></div></div>
                <div class="rail-item"><div class="rail-btn skeleton-circle"></div></div>
              </aside>
              <article class="detail-main">
                <div class="detail-hero">
                  <div class="detail-emoji" aria-hidden="true">${escapeHtml(preview.emoji)}</div>
                  <div style="min-width:0;flex:1">
                    <h1 class="detail-title">${escapeHtml(preview.subject)}</h1>
                    <div class="detail-meta">
                      ${preview.projectBadge ? `<span class="routine-badge">${escapeHtml(preview.projectBadge)}</span>` : ''}
                      <span>${escapeHtml(preview.kbType)}</span>
                      <span class="tabular">#${preview.id}</span>
                      <span>${escapeHtml(preview.author)}</span>
                      <span class="tabular">更新 ${formatDate(preview.updatedOn)}</span>
                    </div>
                  </div>
                </div>
                <div class="skeleton-body" aria-busy="true" aria-label="本文を読み込み中">
                  <div class="skeleton-line h-lg w-45"></div>
                  <div class="skeleton-line w-100"></div>
                  <div class="skeleton-line w-92"></div>
                  <div class="skeleton-line w-78"></div>
                  <div class="skeleton-line h-lg w-35" style="margin-top:10px"></div>
                  <div class="skeleton-line w-100"></div>
                  <div class="skeleton-line w-85"></div>
                </div>
              </article>
              <aside class="detail-sidebar" aria-hidden="true">
                <div class="toc-sidebar">
                  <div class="skeleton-line w-45" style="margin-bottom:12px"></div>
                  <div class="skeleton-line w-85" style="margin-bottom:8px"></div>
                  <div class="skeleton-line w-78"></div>
                </div>
              </aside>
            </div>
          </main>
        `,
      };
    }
    return {
      html: `<main class="container"><div class="empty-state">記事を読み込んでいます...</div></main>`,
      headings: [],
    };
  }

  const detail = state.articleDetail;
  const a = detail.article;
  const parsed = parseArticleBody(a.description, {
    articleMap: board.articleMap,
    redmineBaseUrl: board.config.redmineBaseUrl,
    articleMacroMap: board.config.articleMacroMap,
    attachments: a.attachments,
    textFormatting: board.config.textFormatting,
  });

  const me = board.currentUser.toLowerCase();
  const meKey = (board.currentUserKey || me).toLowerCase();
  const clickedToday = a.reactions.daily?.[meKey] === board.today || a.reactions.daily?.[me] === board.today;
  const isFav = getFavoritesSet().has(a.id);

  const apiBase = `${window.location.origin}${resolveAppPath('/api')}`;
  const copilotUpdateHref = buildCopilotDeepLink(
    board.config.copilot,
    `既存記事 #${a.id}「${a.subject}」を最新情報へブラッシュアップしたいです。kb-submit を使い、GET ${apiBase}/articles/${a.id} で内容を確認し、差分案を作って承認後に PUT ${apiBase}/articles/${a.id} で更新してください。`,
    board.config.copilot.submitAgent,
  );
  const copilotPromoteSOSHref = buildCopilotDeepLink(
    board.config.copilot,
    `困りごと #${a.id}「${a.subject}」と回答コメント（GET ${apiBase}/articles/${a.id}）をもとに、kb-submit で再利用可能なナレッジ記事を作成してください。`,
    board.config.copilot.submitAgent,
  );

  const parentLinksHtml =
    detail.parentContexts && detail.parentContexts.length > 0
      ? `<div class="parent-summary-links">
          ${detail.parentContexts
            .map(
              (ctx) =>
                `<a class="parent-summary-link" href="?article=${ctx.summaryId}" data-article-id="${ctx.summaryId}"><span aria-hidden="true">${escapeHtml(ctx.summaryEmoji)}</span><span>${escapeHtml(ctx.summaryTitle)}</span></a>`,
            )
            .join('')}
        </div>`
      : '';

  // Quiet age notice banner only (no manual stale management UI)
  const ageBannerHtml = a.isStaleByAge
    ? `<div class="age-banner">この記事は最終更新（${formatDate(a.updatedOn)}）から 1 年以上経過しています。最新状況は必要に応じてご確認ください。</div>`
    : '';

  const attachmentsHtml =
    a.attachments && a.attachments.length > 0
      ? `
      <section class="detail-section">
        <h2 class="detail-section-title">${icons.paperclip()} 添付ファイル（${a.attachments.length}件）</h2>
        <div class="attachment-list">
          ${a.attachments
            .map(
              (att) => `
            <div class="attachment-row">
              <div class="att-info">
                ${icons.file()}
                <span class="att-name" title="${escapeHtml(att.filename)}">${escapeHtml(att.filename)}</span>
                <span class="att-size tabular">${formatBytes(att.filesize)}</span>
              </div>
              <div style="display:flex;gap:6px;flex-shrink:0">
                ${att.isPdf ? `<button type="button" class="btn ${state.activePdfAttachmentId === att.id ? 'btn-active' : ''}" data-preview-pdf="${att.id}">PDF表示</button>` : ''}
                <a class="btn" href="${escapeHtml(resolveAppPath(att.proxyUrl))}" download>${icons.download()} 保存</a>
              </div>
            </div>
          `,
            )
            .join('')}
        </div>
      </section>
    `
      : '';

  // Parent summary article: render related knowledge list in the right sidebar
  const summaryChildrenCardHtml =
    detail.summaryChildren && detail.summaryChildren.length > 0
      ? `
      <section class="summary-outline-card" aria-label="関連ナレッジ">
        <div class="summary-outline-head">
          <span>関連ナレッジ</span>
          <span class="tabular" style="color:var(--text-muted)">${detail.summaryChildren.length}件</span>
        </div>
        <ul class="summary-outline-list">
          ${detail.summaryChildren
            .map(
              (child) => `
            <li class="summary-outline-item">
              <a class="summary-outline-link" href="?article=${child.id}" data-article-id="${child.id}">
                <span aria-hidden="true">${escapeHtml(child.emoji)}</span>
                <span>${escapeHtml(child.subject)}</span>
              </a>
            </li>
          `,
            )
            .join('')}
        </ul>
      </section>
    `
      : '';

  const canResolveSOS = a.kbType === '困りごと' && a.statusKind !== 'resolved';

  const commentsHtml = `
    <section id="kb-comments" class="detail-section">
      <div style="display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:8px;margin-bottom:10px">
        <h2 class="detail-section-title" style="margin:0">コメント（${a.journals?.length || 0}件）</h2>
        ${a.kbType === '困りごと' ? `<a class="btn" href="${escapeHtml(copilotPromoteSOSHref)}">${icons.sparkles()} ナレッジ記事へ昇華</a>` : ''}
      </div>
      ${
        a.journals && a.journals.length > 0
          ? a.journals
              .map(
                (j) => `
          <div class="comment-item">
            <div class="comment-meta"><strong>${escapeHtml(j.author)}</strong> · <span class="tabular">${formatDate(j.createdOn)}</span></div>
            <div class="comment-body">${renderCommentBody(j.notes, board)}</div>
          </div>
        `,
              )
              .join('')
          : `<p style="font-size:var(--text-sm);color:var(--text-muted);margin:0 0 8px 0">まだコメントはありません。</p>`
      }
      <form id="comment-form" class="comment-form">
        <textarea id="comment-notes" class="form-textarea" style="min-height:84px" required placeholder="回答や補足メモを入力（@ユーザー名 でメンション通知 / Ctrl+Enter で送信）"></textarea>
        <div class="comment-form-footer">
          <div></div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">
            ${
              canResolveSOS
                ? `<button type="button" class="btn" id="comment-resolve-btn" data-resolve-sos>${icons.checkCircle()} 解決済みにする</button>`
                : ''
            }
            <button type="submit" class="btn btn-primary" id="comment-submit-btn">${icons.send()} 返信する</button>
          </div>
        </div>
      </form>
    </section>
  `;

  // Child article sidebar: clean summary outline (no checkboxes) + sticky TOC
  const summaryCardsHtml = (detail.parentContexts || [])
    .filter((ctx) => ctx.steps && ctx.steps.length > 0)
    .map((ctx) =>
      renderSummaryOutlineCard(ctx.summaryId, ctx.summaryTitle, ctx.summaryEmoji, ctx.steps!, a.id),
    )
    .join('');

  const tocHtml =
    parsed.headings.length > 0
      ? `
      <nav class="toc-sidebar" aria-label="目次">
        <h3 class="toc-title">目次</h3>
        <ul class="toc-list">
          ${parsed.headings
            .map(
              (h) =>
                `<li><a class="toc-link level-${h.level}" href="#${h.id}" data-toc-id="${h.id}">${escapeHtml(h.text)}</a></li>`,
            )
            .join('')}
        </ul>
      </nav>
    `
      : '';

  const relationsHtml =
    a.relations && a.relations.length > 0
      ? `
      <nav class="toc-sidebar" aria-label="関連チケット">
        <h3 class="toc-title">関連チケット</h3>
        <ul class="toc-list">
          ${a.relations
            .map((rel) =>
              rel.inHub
                ? `<li><a class="toc-link" href="?article=${rel.issueId}" data-article-id="${rel.issueId}">${escapeHtml(rel.emoji || '📄')} #${rel.issueId} ${escapeHtml(rel.subject || '')}</a></li>`
                : `<li><a class="toc-link" href="${escapeHtml(rel.redmineUrl || '#')}" target="_blank" rel="noopener noreferrer">#${rel.issueId}（Redmine）</a></li>`,
            )
            .join('')}
        </ul>
      </nav>
    `
      : '';

  const sidebarHtml = `
    <aside class="detail-sidebar">
      ${tocHtml}
      ${summaryChildrenCardHtml}
      ${summaryCardsHtml}
      ${relationsHtml}
    </aside>
  `;

  const actionRailHtml = `
    <aside class="detail-action-rail" aria-label="記事アクション">
      <div class="rail-item">
        <button
          type="button"
          class="rail-btn ${clickedToday ? 'is-active' : ''}"
          data-react-helpful
          aria-label="役に立った"
          title="${clickedToday ? '本日押し済み（クリックで取り消し）' : '役に立った（1日1回押せます）'}"
        >${icons.thumbsUp()}</button>
        <span id="kb-helpful-count" class="rail-count tabular">${a.helpfulCount}</span>
      </div>
      <div class="rail-item">
        <button
          type="button"
          class="rail-btn ${isFav ? 'is-fav' : ''}"
          data-toggle-fav
          aria-label="${isFav ? 'お気に入り解除' : 'お気に入り登録'}"
          title="${isFav ? 'お気に入り済み（クリックで解除）' : 'お気に入りに追加'}"
        >${icons.star(isFav)}</button>
        <span class="rail-count">保存</span>
      </div>
      <div class="rail-item">
        <button
          type="button"
          class="rail-btn"
          data-copy-url
          aria-label="記事URLをコピー"
          title="記事URLをコピー"
        >${icons.link()}</button>
        <span class="rail-count">URL</span>
      </div>
      <div class="rail-item">
        <button
          type="button"
          class="rail-btn"
          data-scroll-comments
          aria-label="コメントへ移動"
          title="コメント欄へ移動"
        >${icons.messageCircle()}</button>
        <span class="rail-count tabular">${a.journals?.length || 0}</span>
      </div>
    </aside>
  `;

  return {
    headings: parsed.headings,
    html: `
      <main class="container">
        <div class="detail-topbar">
          <button type="button" class="btn btn-ghost" data-back-list>${icons.chevronLeft()} 一覧に戻る</button>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            ${canResolveSOS ? `<button type="button" class="btn" data-resolve-sos-top>${icons.checkCircle()} 解決済みにする</button>` : ''}
            <a class="btn btn-ghost" href="${escapeHtml(copilotUpdateHref)}">${icons.edit()} Copilotで更新</a>
            <button type="button" class="btn btn-ghost" data-toggle-archive>
              ${icons.archive()} ${a.archived ? 'アーカイブ解除' : 'アーカイブ'}
            </button>
            ${a.redmineUrl ? `<a class="btn" href="${escapeHtml(a.redmineUrl)}" target="_blank" rel="noopener noreferrer">${icons.externalLink()} Redmineで開く</a>` : ''}
          </div>
        </div>

        ${ageBannerHtml}

        <div class="detail-layout">
          ${actionRailHtml}

          <article class="detail-main">
            ${parentLinksHtml}
            <div class="detail-hero">
              <div class="detail-emoji" aria-hidden="true">${escapeHtml(a.emoji)}</div>
              <div style="min-width:0;flex:1">
                <h1 class="detail-title">${escapeHtml(a.subject)}</h1>
                <div class="detail-meta">
                  ${a.projectBadge ? `<button type="button" class="routine-badge" data-filter-routine title="詳細検索で定型業務のみ表示">${escapeHtml(a.projectBadge)}</button>` : ''}
                  ${a.kbType === '困りごと' && a.statusKind === 'resolved' ? `<span class="status-text-ok">解決済み</span>` : ''}
                  ${a.kbType === '困りごと' && a.statusKind !== 'resolved' ? `<span class="status-text-warn">回答待ち</span>` : ''}
                  <span>${escapeHtml(a.kbType)}</span>
                  <span class="tabular">#${a.id}</span>
                  <span>${escapeHtml(a.author)}</span>
                  <span class="tabular">更新 ${formatDate(a.updatedOn)}</span>
                  <span class="stat-item tabular" title="アクセス数">${icons.eye()} ${a.viewCount}</span>
                  <span id="kb-detail-archived-badge"${a.archived ? '' : ' style="display:none"'}>アーカイブ済み</span>
                </div>
              </div>
            </div>

            <div class="article-content">${parsed.html}</div>

            ${attachmentsHtml}
            ${state.activePdfAttachmentId ? `<div id="kb-pdf-mount"></div>` : ''}
            ${commentsHtml}
          </article>

          ${sidebarHtml}
        </div>
      </main>
    `,
  };
}

function renderModal(board: BoardData): string {
  if (state.modal === 'sos') {
    return `
      <div class="modal-backdrop" data-close-modal-backdrop>
        <div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="sos-modal-title">
          <div class="modal-header">
            <h2 id="sos-modal-title" style="display:inline-flex;align-items:center;gap:8px">${icons.messageCircle()} 困りごとを相談する</h2>
            <button type="button" class="btn btn-ghost" data-close-modal aria-label="閉じる">${icons.close()}</button>
          </div>
          <form id="sos-form">
            <input id="sos-subject" class="sos-composer-title" required placeholder="何で困っていますか？（例：SampleApp デバッグビルドのリンクエラー）" value="${escapeHtml(state.sosInitialSubject)}" />
            <div id="sos-dup-container"></div>
            <textarea id="sos-desc" class="sos-composer-body" placeholder="初歩的な疑問・未整理のメモでもOKです。エラーログや試したことをそのまま貼り付けてください。"></textarea>
            <div class="sos-composer-footer" style="justify-content:flex-end">
              <div style="display:flex;gap:8px">
                <button type="button" class="btn btn-ghost" data-close-modal>キャンセル</button>
                <button type="submit" class="btn btn-primary" id="sos-submit-btn">投稿する</button>
              </div>
            </div>
          </form>
        </div>
      </div>
    `;
  }

  if (state.modal === 'skills') {
    const appBase = `${window.location.origin}${resolveAppPath('/')}`.replace(/\/+$/, '');
    const apiBase = `${window.location.origin}${resolveAppPath('/api')}`;
    const bundleUrl = `${apiBase}/skills/bundle.zip`;
    const copilotSetupHref = buildCopilotDeepLink(
      board.config.copilot,
      `社内ナレッジハブ（${appBase}）の Agent Skill をセットアップしてください。\n1. ${bundleUrl} をダウンロードして展開する（PowerShell の Invoke-WebRequest -UseDefaultCredentials と Expand-Archive を使用）。\n2. 展開した kb-search と kb-submit フォルダを、現在のリポジトリの .github/skills/（またはユーザーホームの .copilot/skills/）へ配置する。\n3. ${apiBase}/health へ疎通確認し、完了を報告してください（MCP や Redmine API キーの設定は不要です）。`,
      '',
    );

    return `
      <div class="modal-backdrop" data-close-modal-backdrop>
        <div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="skills-modal-title">
          <div class="modal-header">
            <h2 id="skills-modal-title">Copilot スキル セットアップ（MCP 不要）</h2>
            <button type="button" class="btn btn-ghost" data-close-modal aria-label="閉じる">${icons.close()}</button>
          </div>

          <h3 class="modal-step-title">1. Copilot App に自動導入を任せる（おすすめ）</h3>
          <p style="font-size:var(--text-sm);color:var(--text-muted);margin:0 0 10px 0">
            ボタン 1 つで Copilot がスキル ZIP の取得・配置・接続確認まで自動実行します（クライアント側の Redmine API キー設定は不要です）。
          </p>
          <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-bottom:16px">
            <a class="btn btn-primary" href="${escapeHtml(copilotSetupHref)}">${icons.sparkles()} Copilot App で自動導入する</a>
            <button type="button" class="btn" data-test-mcp>API 疎通チェック</button>
            ${
              state.mcpTestStatus
                ? `<span style="font-size:var(--text-sm);font-weight:700;color:${state.mcpTestStatus.ok ? 'var(--ok-fg)' : 'var(--warn-fg)'}">${escapeHtml(state.mcpTestStatus.message)}</span>`
                : ''
            }
          </div>

          <h3 class="modal-step-title">2. 手動で導入する場合（ZIP を展開して配置）</h3>
          <p style="font-size:var(--text-sm);color:var(--text-muted);margin:0 0 8px 0">
            展開先：リポジトリ共有なら <code>.github/skills/</code>、個人用なら <code>%USERPROFILE%\\.copilot\\skills\\</code>
          </p>
          <div class="attachment-list">
            ${board.skills
              .map(
                (sk) => `
              <div class="attachment-row">
                <div style="min-width:0;flex:1">
                  <div class="att-name">${escapeHtml(sk.name)}</div>
                  <div style="font-size:var(--text-sm);color:var(--text-muted)">${escapeHtml(sk.filename)}</div>
                </div>
                <div style="display:flex;gap:6px;flex-shrink:0">
                  ${sk.articleId ? `<button type="button" class="btn btn-ghost" data-article-id="${sk.articleId}">詳細</button>` : ''}
                  <a class="btn" href="${escapeHtml(resolveAppPath(sk.downloadUrl))}" download>${icons.download()} ZIP</a>
                </div>
              </div>
            `,
              )
              .join('')}
          </div>
        </div>
      </div>
    `;
  }

  return '';
}

function renderAll() {
  const root = document.getElementById('app');
  if (!root) return;
  root.innerHTML = `${renderHeader()}<div id="kb-main-slot"></div><div id="kb-modal-slot"></div>`;
  shellMounted = true;
  bindHeaderEvents();
  renderMainOnly();
  renderModalOnly();
}

function renderMainOnly() {
  if (!shellMounted) {
    renderAll();
    return;
  }
  const slot = document.getElementById('kb-main-slot');
  if (!slot) return;

  if (state.loading) {
    slot.innerHTML = `<main class="container"><div class="empty-state">ナレッジを読み込んでいます...</div></main>`;
    return;
  }
  if (state.error || !state.board) {
    slot.innerHTML = `<main class="container"><div class="empty-state"><p>読み込みエラー: ${escapeHtml(state.error || 'unknown')}</p><button class="btn btn-primary" data-refresh>再読み込み</button></div></main>`;
    bindMainEvents();
    return;
  }

  let bodyHtml = '';
  let headings: TocHeading[] = [];
  if (state.selectedArticleId) {
    const res = renderDetailView(state.board);
    bodyHtml = res.html;
    headings = res.headings;
  } else if (state.viewMode === 'dashboard') {
    bodyHtml = renderDashboardView(state.board);
  } else if (state.viewMode === 'search') {
    bodyHtml = renderAdvancedSearchView(state.board);
  } else {
    bodyHtml = renderListView(state.board);
  }

  slot.innerHTML = bodyHtml;
  updateDocumentTitle();
  updateHeaderCopilotLink();
  updateHeaderActiveNav();
  bindMainEvents();

  if (state.selectedArticleId && state.articleDetail) {
    setupTocScrollSpy(headings);
    highlightArticleBodyTerms(state.searchQuery);
    bindArticleLightbox();
    void mountActivePdf();
  }
}

function renderModalOnly() {
  const slot = document.getElementById('kb-modal-slot');
  if (!slot) return;
  slot.innerHTML = state.board ? renderModal(state.board) : '';
  bindModalEvents();
}

function renderCreateMenuOnly() {
  const slot = document.getElementById('kb-create-menu-slot');
  if (!slot || !state.board) return;
  slot.innerHTML = renderCreateMenuList(state.board);
  slot.querySelectorAll('[data-open-modal]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.createMenuOpen = false;
      renderCreateMenuOnly();
      state.sosInitialSubject = '';
      state.modal = (btn.getAttribute('data-open-modal') as 'sos' | 'skills') || 'none';
      state.mcpTestStatus = null;
      renderModalOnly();
    });
  });
}

function updateHeaderActiveNav() {
  const searchBtn = document.querySelector('.site-header [data-open-search]');
  const dashBtn = document.querySelector('.site-header [data-open-dashboard]');
  const headerSearch = document.querySelector('.site-header .header-search');
  const isAdvSearch = !state.selectedArticleId && state.viewMode === 'search';
  searchBtn?.classList.toggle('active', isAdvSearch);
  dashBtn?.classList.toggle('active', !state.selectedArticleId && state.viewMode === 'dashboard');
  headerSearch?.classList.toggle('is-hidden', isAdvSearch);
}

function updateHeaderCopilotLink() {
  if (!state.board) return;
  const link = document.getElementById('kb-copilot-search-link') as HTMLAnchorElement | null;
  if (!link) return;
  link.href = buildCopilotDeepLink(
    state.board.config.copilot,
    state.searchQuery
      ? `社内ナレッジ（kb-search）を使って「${state.searchQuery}」について2プロジェクト横断で調べて教えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。`
      : '社内ナレッジ（kb-search）を使って質問に答えてください。回答には必ず Knowledge Hub の記事 URL を含めてください。',
    state.board.config.copilot.searchAgent,
  );
}

async function mountActivePdf() {
  if (!state.activePdfAttachmentId || !state.articleDetail) return;
  const mount = document.getElementById('kb-pdf-mount');
  if (!mount) return;
  const att = state.articleDetail.article.attachments?.find((x) => x.id === state.activePdfAttachmentId);
  if (!att) return;
  if (pdfController) {
    pdfController.destroy();
    pdfController = null;
  }
  const { mountPdfSlideViewer } = await import('./pdfViewer');
  pdfController = await mountPdfSlideViewer(mount, resolveAppPath(`${att.proxyUrl}?inline=1`), att.filename);
}

function setupTocScrollSpy(headings: TocHeading[]) {
  if (tocObserver) tocObserver.disconnect();
  if (headings.length === 0) return;

  const setActive = (id: string) => {
    document.querySelectorAll('.toc-link').forEach((el) => {
      el.classList.toggle('active', el.getAttribute('data-toc-id') === id);
    });
  };
  setActive(headings[0].id);

  tocObserver = new IntersectionObserver(
    (entries) => {
      const visible = entries.find((e) => e.isIntersecting);
      if (visible?.target?.id) {
        setActive(visible.target.id);
      }
    },
    { rootMargin: '-76px 0px -70% 0px', threshold: 0.1 },
  );

  for (const h of headings) {
    const el = document.getElementById(h.id);
    if (el) tocObserver.observe(el);
  }
}

function bindHeaderEvents() {
  document.querySelector('[data-go-home]')?.addEventListener('click', () => {
    cleanupDetailWidgets();
    state.selectedArticleId = null;
    state.articleDetail = null;
    state.viewMode = 'top';
    state.activeTab = 'latest';
    state.searchQuery = '';
    state.createMenuOpen = false;
    const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
    if (inp) inp.value = '';
    pushURLState();
    renderCreateMenuOnly();
    renderMainOnly();
  });

  document.querySelector('.site-header [data-open-search]')?.addEventListener('click', () => {
    cleanupDetailWidgets();
    state.selectedArticleId = null;
    state.articleDetail = null;
    state.viewMode = 'search';
    state.createMenuOpen = false;
    pushURLState();
    renderCreateMenuOnly();
    renderMainOnly();
    (document.getElementById('adv-query') as HTMLInputElement | null)?.focus();
  });

  document.querySelector('.site-header [data-open-dashboard]')?.addEventListener('click', () => {
    cleanupDetailWidgets();
    closeSearchDropdown();
    state.selectedArticleId = null;
    state.articleDetail = null;
    state.viewMode = 'dashboard';
    state.createMenuOpen = false;
    pushURLState();
    renderCreateMenuOnly();
    renderMainOnly();
    void fetchBoard()
      .then((b) => {
        state.board = b;
        if (!state.selectedArticleId && state.viewMode === 'dashboard') {
          renderMainOnly();
        }
      })
      .catch(() => {
        // ignore transient refresh failure
      });
  });

  document.querySelector('[data-toggle-create-menu]')?.addEventListener('click', (e) => {
    e.stopPropagation();
    state.createMenuOpen = !state.createMenuOpen;
    renderCreateMenuOnly();
  });

  document.querySelectorAll('.site-header [data-open-modal]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.createMenuOpen = false;
      renderCreateMenuOnly();
      state.sosInitialSubject = '';
      state.modal = (btn.getAttribute('data-open-modal') as 'sos' | 'skills') || 'none';
      state.mcpTestStatus = null;
      renderModalOnly();
    });
  });

  document.querySelector('.site-header [data-toggle-theme]')?.addEventListener('click', () => {
    const next = getCurrentTheme() === 'dark' ? 'light' : 'dark';
    applyTheme(next, true);
  });

  document.querySelector('.site-header [data-refresh]')?.addEventListener('click', async () => {
    try {
      await refreshCache();
      await loadBoard();
      showToast('最新データに更新しました');
    } catch (err) {
      showToast(`更新エラー: ${err instanceof Error ? err.message : String(err)}`);
    }
  });

  const searchInput = document.getElementById('kb-search-input') as HTMLInputElement | null;
  if (searchInput) {
    const applySearch = () => {
      state.searchQuery = searchInput.value;
      updateHeaderCopilotLink();
      if (state.selectedArticleId || state.viewMode !== 'top') {
        renderSearchDropdown();
        return;
      }
      closeSearchDropdown();
      pushURLState(true);
      updateTopListPartial();
    };
    const scheduleSearch = () => {
      if (searchDebounceTimer) window.clearTimeout(searchDebounceTimer);
      searchDebounceTimer = window.setTimeout(applySearch, 120);
    };
    searchInput.addEventListener('compositionstart', () => {
      isComposingSearch = true;
    });
    searchInput.addEventListener('compositionend', () => {
      isComposingSearch = false;
      if (searchDebounceTimer) window.clearTimeout(searchDebounceTimer);
      applySearch();
    });
    searchInput.addEventListener('input', () => {
      if (!isComposingSearch) scheduleSearch();
    });
    searchInput.addEventListener('focus', () => {
      if ((state.selectedArticleId || state.viewMode !== 'top') && searchInput.value.trim()) {
        state.searchQuery = searchInput.value;
        renderSearchDropdown();
      }
    });
    searchInput.addEventListener('keydown', (e) => {
      if (!searchDropdownOpen) return;
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (searchDropdownHits.length > 0) {
          searchDropdownIndex = (searchDropdownIndex + 1) % searchDropdownHits.length;
          updateSearchDropdownSelection();
        }
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (searchDropdownHits.length > 0) {
          searchDropdownIndex =
            (searchDropdownIndex - 1 + searchDropdownHits.length) % searchDropdownHits.length;
          updateSearchDropdownSelection();
        }
      } else if (e.key === 'Enter' && !isComposingSearch) {
        e.preventDefault();
        const picked = searchDropdownHits[searchDropdownIndex];
        closeSearchDropdown();
        if (picked) {
          void openArticle(picked.id, true);
        } else {
          cleanupDetailWidgets();
          state.selectedArticleId = null;
          state.articleDetail = null;
          state.viewMode = 'search';
          pushURLState();
          renderMainOnly();
        }
      }
    });
  }
}

function bindMainEvents() {
  const slot = document.getElementById('kb-main-slot');
  if (!slot) return;

  slot.querySelectorAll('[data-refresh]').forEach((btn) => {
    btn.addEventListener('click', () => void loadBoard());
  });

  slot.querySelectorAll('[data-dash-metric]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.dashMetric =
        (btn.getAttribute('data-dash-metric') as AppState['dashMetric']) || 'activities';
      renderMainOnly();
    });
  });

  slot.querySelectorAll('[data-go-home]').forEach((btn) => {
    btn.addEventListener('click', () => {
      cleanupDetailWidgets();
      state.selectedArticleId = null;
      state.articleDetail = null;
      state.viewMode = 'top';
      pushURLState();
      renderMainOnly();
    });
  });

  slot.querySelectorAll('[data-open-search]').forEach((btn) => {
    btn.addEventListener('click', () => {
      cleanupDetailWidgets();
      state.selectedArticleId = null;
      state.articleDetail = null;
      state.viewMode = 'search';
      pushURLState();
      renderMainOnly();
      (document.getElementById('adv-query') as HTMLInputElement | null)?.focus();
    });
  });

  slot.querySelectorAll('[data-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.viewMode = 'top';
      state.activeTab = (btn.getAttribute('data-tab') as TabKey) || 'latest';
      state.searchQuery = '';
      const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
      if (inp) inp.value = '';
      pushURLState();
      renderMainOnly();
    });
  });

  slot.querySelectorAll('[data-spotlight-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const next = (btn.getAttribute('data-spotlight-tab') as SpotlightTabKey) || 'used';
      if (state.spotlightTab === next || !state.board) return;
      state.spotlightTab = next;
      slot.querySelectorAll('[data-spotlight-tab]').forEach((b) => {
        const isActive = b.getAttribute('data-spotlight-tab') === next;
        b.classList.toggle('active', isActive);
        b.setAttribute('aria-selected', String(isActive));
      });
      const panel = document.getElementById('kb-spotlight-panel');
      if (panel) {
        panel.innerHTML = renderSpotlightTabBody(state.board);
        bindArticleNavigation(panel);
      }
    });
  });

  // Clicking 定型業務 badge opens Advanced Search pre-filtered to routine procedures
  slot.querySelectorAll('[data-filter-routine]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const keepQuery = !state.selectedArticleId && state.viewMode === 'search';
      cleanupDetailWidgets();
      state.selectedArticleId = null;
      state.articleDetail = null;
      state.viewMode = 'search';
      state.advScope = 'routine';
      if (!keepQuery) {
        state.searchQuery = '';
        const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
        if (inp) inp.value = '';
      }
      pushURLState();
      renderMainOnly();
    });
  });

  // Dedicated Advanced Search keyword input (IME-safe, updates results & header search box)
  const advQuery = slot.querySelector('#adv-query') as HTMLInputElement | null;
  if (advQuery) {
    let advComposing = false;
    const applyAdvQuery = () => {
      state.searchQuery = advQuery.value;
      const hdrInp = document.getElementById('kb-search-input') as HTMLInputElement | null;
      if (hdrInp) hdrInp.value = state.searchQuery;
      pushURLState(true);
      const advCopilot = document.getElementById('kb-adv-copilot-link') as HTMLAnchorElement | null;
      if (advCopilot && state.board) {
        advCopilot.href = buildCopilotDeepLink(
          state.board.config.copilot,
          buildCopilotSearchPrompt(state.searchQuery),
          state.board.config.copilot.searchAgent,
        );
      }
      const clearBtn = document.getElementById('kb-adv-clear-btn');
      if (clearBtn) clearBtn.style.display = hasActiveAdvFilters() ? '' : 'none';
      const resBox = document.getElementById('kb-adv-results');
      const countEl = document.getElementById('kb-adv-count');
      if (resBox && state.board) {
        const filtered = getFilteredArticles();
        if (countEl) countEl.textContent = String(filtered.length);
        resBox.innerHTML = renderAdvResultsMarkup(state.board, filtered);
        bindArticleNavigation(resBox);
        resBox.querySelectorAll('[data-open-modal]').forEach((btn) => {
          btn.addEventListener('click', () => {
            const modalType = (btn.getAttribute('data-open-modal') as 'sos' | 'skills') || 'none';
            state.sosInitialSubject =
              modalType === 'sos' && btn.getAttribute('data-prefill-sos') === '1'
                ? state.searchQuery.trim()
                : '';
            state.modal = modalType;
            renderModalOnly();
          });
        });
        resBox.querySelector('[data-clear-filters]')?.addEventListener('click', () => {
          state.searchQuery = '';
          state.advScope = 'all';
          state.advType = '';
          state.advSort = 'updated';
          state.advStaleOnly = false;
          state.includeArchived = false;
          if (hdrInp) hdrInp.value = '';
          pushURLState();
          renderMainOnly();
        });
      }
    };
    advQuery.addEventListener('compositionstart', () => {
      advComposing = true;
    });
    advQuery.addEventListener('compositionend', () => {
      advComposing = false;
      if (advSearchDebounceTimer) window.clearTimeout(advSearchDebounceTimer);
      applyAdvQuery();
    });
    advQuery.addEventListener('input', () => {
      if (advComposing) return;
      if (advSearchDebounceTimer) window.clearTimeout(advSearchDebounceTimer);
      advSearchDebounceTimer = window.setTimeout(applyAdvQuery, 120);
    });
  }

  slot.querySelector('#adv-scope')?.addEventListener('change', (e) => {
    state.advScope = ((e.target as HTMLSelectElement).value as ScopeFilter) || 'all';
    pushURLState();
    renderMainOnly();
  });
  slot.querySelector('#adv-type')?.addEventListener('change', (e) => {
    state.advType = (e.target as HTMLSelectElement).value;
    pushURLState();
    renderMainOnly();
  });
  slot.querySelector('#adv-sort')?.addEventListener('change', (e) => {
    state.advSort = ((e.target as HTMLSelectElement).value as SortKey) || 'updated';
    pushURLState();
    renderMainOnly();
  });
  slot.querySelector('#adv-stale-only')?.addEventListener('change', (e) => {
    state.advStaleOnly = (e.target as HTMLInputElement).checked;
    pushURLState();
    renderMainOnly();
  });
  slot.querySelector('#toggle-archived')?.addEventListener('change', (e) => {
    state.includeArchived = (e.target as HTMLInputElement).checked;
    pushURLState();
    renderMainOnly();
  });

  slot.querySelector('[data-clear-filters]')?.addEventListener('click', () => {
    state.searchQuery = '';
    state.advScope = 'all';
    state.advType = '';
    state.advSort = 'updated';
    state.advStaleOnly = false;
    state.includeArchived = false;
    const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
    if (inp) inp.value = '';
    pushURLState();
    renderMainOnly();
  });

  slot.querySelectorAll('[data-open-modal]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const modalType = (btn.getAttribute('data-open-modal') as 'sos' | 'skills') || 'none';
      state.sosInitialSubject =
        modalType === 'sos' && btn.getAttribute('data-prefill-sos') === '1'
          ? state.searchQuery.trim()
          : '';
      state.modal = modalType;
      state.mcpTestStatus = null;
      renderModalOnly();
    });
  });

  // Server-synced favorite toggle (in-place update to preserve PDF & draft comment)
  slot.querySelector('[data-toggle-fav]')?.addEventListener('click', async (e) => {
    if (!state.selectedArticleId || !state.board) return;
    const btn = e.currentTarget as HTMLButtonElement;
    btn.disabled = true;
    try {
      const res = await toggleFavoriteAPI(state.selectedArticleId);
      state.board.favorites = res.favorites;
      btn.classList.toggle('is-fav', res.added);
      btn.innerHTML = icons.star(res.added);
      btn.title = res.added ? 'お気に入り済み（クリックで解除）' : 'お気に入りに追加';
      btn.setAttribute('aria-label', res.added ? 'お気に入り解除' : 'お気に入り登録');
      showToast(res.added ? 'お気に入りに追加しました' : 'お気に入りから外しました');
    } catch (err) {
      showToast(`お気に入り更新失敗: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      btn.disabled = false;
    }
  });

  bindArticleNavigation(slot);

  slot.querySelector('[data-back-list]')?.addEventListener('click', closeArticle);

  slot.querySelector('[data-copy-url]')?.addEventListener('click', () => {
    void copyToClipboard(window.location.href, '記事URLをコピーしました');
  });
  slot.querySelector('[data-scroll-comments]')?.addEventListener('click', () => {
    document.getElementById('kb-comments')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  });
  slot.querySelectorAll('[data-copy-unc]').forEach((btn) => {
    btn.addEventListener('click', () => {
      void copyToClipboard(btn.getAttribute('data-copy-unc') || '', '共有フォルダパスをコピーしました');
    });
  });
  slot.querySelectorAll('[data-copy-code]').forEach((btn) => {
    btn.addEventListener('click', () => {
      void copyToClipboard(btn.getAttribute('data-copy-code') || '', 'コードをコピーしました');
    });
  });

  slot.querySelectorAll('[data-preview-pdf]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.activePdfAttachmentId = Number(btn.getAttribute('data-preview-pdf'));
      renderMainOnly();
    });
  });

  // Daily repeatable + same-day toggleable "役に立った" (in-place update to preserve PDF & draft comment)
  slot.querySelector('[data-react-helpful]')?.addEventListener('click', async (e) => {
    if (!state.selectedArticleId) return;
    const btn = e.currentTarget as HTMLButtonElement;
    btn.disabled = true;
    try {
      const res = await toggleHelpful(state.selectedArticleId);
      if (state.articleDetail) {
        state.articleDetail.article.reactions = res.reactions;
        state.articleDetail.article.helpfulCount = res.helpfulCount;
      }
      if (state.board) {
        const art = state.board.articles.find((a) => a.id === state.selectedArticleId);
        if (art) {
          art.reactions = res.reactions;
          art.helpfulCount = res.helpfulCount;
        }
      }
      btn.classList.toggle('is-active', res.added);
      btn.title = res.added
        ? '本日押し済み（クリックで取り消し）'
        : '役に立った（1日1回押せます）';
      const cntEl = document.getElementById('kb-helpful-count');
      if (cntEl) cntEl.textContent = String(res.helpfulCount);
      showToast(res.added ? '「役に立った」を記録しました' : '本日の「役に立った」を取り消しました');
      void fetchBoard()
        .then((b) => {
          state.board = b;
        })
        .catch(() => {
          // ignore transient refresh failure
        });
    } catch (err) {
      showToast(`更新失敗: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      btn.disabled = false;
    }
  });

  // Archive toggle (in-place update to preserve PDF & draft comment)
  slot.querySelector('[data-toggle-archive]')?.addEventListener('click', async (e) => {
    if (!state.selectedArticleId || !state.articleDetail) return;
    const btn = e.currentTarget as HTMLButtonElement;
    const next = !state.articleDetail.article.archived;
    btn.disabled = true;
    try {
      await setArchived(state.selectedArticleId, next);
      state.articleDetail.article.archived = next;
      if (state.board) {
        const art = state.board.articles.find((a) => a.id === state.selectedArticleId);
        if (art) art.archived = next;
      }
      btn.innerHTML = `${icons.archive()} ${next ? 'アーカイブ解除' : 'アーカイブ'}`;
      const badge = document.getElementById('kb-detail-archived-badge');
      if (badge) badge.style.display = next ? '' : 'none';
      showToast(next ? '記事をアーカイブしました' : 'アーカイブを解除しました');
    } catch (err) {
      showToast(`アーカイブ更新失敗: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      btn.disabled = false;
    }
  });

  // One-stop comment reply (+ Ctrl+Enter / Cmd+Enter submit) and GitHub-style SOS resolve
  const commentForm = slot.querySelector('#comment-form') as HTMLFormElement | null;
  const commentNotesEl = slot.querySelector('#comment-notes') as HTMLTextAreaElement | null;
  const resolveBtn = slot.querySelector('#comment-resolve-btn') as HTMLButtonElement | null;
  const topResolveBtn = slot.querySelector('[data-resolve-sos-top]') as HTMLButtonElement | null;

  const syncResolveBtnLabel = () => {
    if (!resolveBtn || !commentNotesEl) return;
    const hasNotes = commentNotesEl.value.trim().length > 0;
    resolveBtn.innerHTML = `${icons.checkCircle()} ${hasNotes ? 'コメントして解決済みにする' : '解決済みにする'}`;
  };
  commentNotesEl?.addEventListener('input', syncResolveBtnLabel);
  commentNotesEl?.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      commentForm?.requestSubmit();
    }
  });

  const submitCommentOrResolve = async (resolveSos: boolean) => {
    if (!state.selectedArticleId || !state.articleDetail) return;
    const notes = commentNotesEl?.value.trim() || '';
    if (!resolveSos && !notes) return;
    if (resolveSos && !notes && !window.confirm('この困りごとを解決済みにしますか？')) {
      return;
    }
    const submitBtn = document.getElementById('comment-submit-btn') as HTMLButtonElement | null;
    if (submitBtn) submitBtn.disabled = true;
    if (resolveBtn) resolveBtn.disabled = true;
    if (topResolveBtn) topResolveBtn.disabled = true;
    try {
      const res = await addComment(state.selectedArticleId, notes, resolveSos);
      state.articleDetail.article.journals = res.journals;
      state.articleDetail.article.statusName = res.statusName;
      state.articleDetail.article.statusKind = res.statusKind as Article['statusKind'];
      state.board = await fetchBoard();
      renderMainOnly();
      showToast(
        resolveSos
          ? notes
            ? '回答を投稿し、解決済みにしました'
            : '困りごとを解決済みにしました'
          : 'コメントを投稿しました',
      );
    } catch (err) {
      if (submitBtn) submitBtn.disabled = false;
      if (resolveBtn) resolveBtn.disabled = false;
      if (topResolveBtn) topResolveBtn.disabled = false;
      showToast(`更新失敗: ${err instanceof Error ? err.message : String(err)}`);
    }
  };

  commentForm?.addEventListener('submit', (e) => {
    e.preventDefault();
    void submitCommentOrResolve(false);
  });
  resolveBtn?.addEventListener('click', () => {
    void submitCommentOrResolve(true);
  });
  topResolveBtn?.addEventListener('click', () => {
    void submitCommentOrResolve(true);
  });
}

function bindModalEvents() {
  const slot = document.getElementById('kb-modal-slot');
  if (!slot) return;

  slot.querySelectorAll('[data-close-modal]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.modal = 'none';
      state.sosInitialSubject = '';
      renderModalOnly();
    });
  });
  slot.querySelector('[data-close-modal-backdrop]')?.addEventListener('click', (e) => {
    if (e.target === e.currentTarget) {
      state.modal = 'none';
      state.sosInitialSubject = '';
      renderModalOnly();
    }
  });
  slot.querySelectorAll('[data-copy-text]').forEach((btn) => {
    btn.addEventListener('click', () => {
      void copyToClipboard(btn.getAttribute('data-copy-text') || '', 'コピーしました');
    });
  });
  slot.querySelector('[data-test-mcp]')?.addEventListener('click', async () => {
    if (!state.board) return;
    state.mcpTestStatus = { ok: true, message: '接続確認中...' };
    renderModalOnly();
    const res = await testApiConnection();
    state.mcpTestStatus = { ok: res.ok, message: res.message };
    renderModalOnly();
  });
  slot.querySelectorAll('[data-article-id]').forEach((el) => {
    el.addEventListener('click', (e) => {
      e.preventDefault();
      const id = Number(el.getAttribute('data-article-id'));
      if (id > 0) {
        state.modal = 'none';
        renderModalOnly();
        void openArticle(id, true);
      }
    });
  });

  const sosForm = slot.querySelector('#sos-form') as HTMLFormElement | null;
  if (sosForm) {
    const subjEl = document.getElementById('sos-subject') as HTMLInputElement;
    const descEl = document.getElementById('sos-desc') as HTMLTextAreaElement;
    const dupContainer = document.getElementById('sos-dup-container') as HTMLElement;

    let dupTimer: number | null = null;
    const triggerDupCheck = () => {
      if (dupTimer) window.clearTimeout(dupTimer);
      dupTimer = window.setTimeout(async () => {
        const subject = subjEl.value.trim();
        if (subject.length < 3) {
          dupContainer.innerHTML = '';
          return;
        }
        try {
          const res = await checkDuplicates({
            subject,
            description: descEl.value,
            limit: 5,
          });
          renderDupCandidates(dupContainer, res.candidates);
        } catch {
          // ignore
        }
      }, 320);
    };

    subjEl.addEventListener('input', triggerDupCheck);
    descEl.addEventListener('input', triggerDupCheck);
    if (subjEl.value.trim().length >= 3) {
      triggerDupCheck();
    }

    sosForm.addEventListener('submit', async (e) => {
      e.preventDefault();
      const submitBtn = document.getElementById('sos-submit-btn') as HTMLButtonElement;
      submitBtn.disabled = true;
      try {
        const created = await createArticle({
          subject: subjEl.value.trim(),
          description: descEl.value.trim(),
          kbType: '困りごと',
          isRoutine: false,
          emoji: '🆘',
        });
        state.modal = 'none';
        state.sosInitialSubject = '';
        renderModalOnly();
        state.board = await fetchBoard();
        showToast(`困りごと #${created.id} を投稿しました`);
        await openArticle(created.id, true);
      } catch (err) {
        submitBtn.disabled = false;
        showToast(`投稿エラー: ${err instanceof Error ? err.message : String(err)}`);
      }
    });
  }
}

function renderDupCandidates(container: HTMLElement, candidates: SimilarCandidate[]) {
  if (!candidates || candidates.length === 0) {
    container.innerHTML = '';
    return;
  }
  container.innerHTML = `
    <div class="dup-box">
      <strong>参考になりそうな既存記事が見つかりました（別切り口ならこのまま投稿できます）</strong>
      <ul class="dup-list">
        ${candidates
          .map(
            (c) =>
              `<li><a href="?article=${c.id}" data-dup-open="${c.id}">${escapeHtml(c.emoji)} #${c.id} ${escapeHtml(c.subject)}</a> <span>(${escapeHtml(c.reasons.join(' / '))})</span></li>`,
          )
          .join('')}
      </ul>
    </div>
  `;
  container.querySelectorAll('[data-dup-open]').forEach((a) => {
    a.addEventListener('click', (e) => {
      e.preventDefault();
      const id = Number(a.getAttribute('data-dup-open'));
      if (id > 0) {
        state.modal = 'none';
        renderModalOnly();
        void openArticle(id, true);
      }
    });
  });
}

async function copyToClipboard(text: string, okMsg: string) {
  try {
    await navigator.clipboard.writeText(text);
    showToast(okMsg);
  } catch {
    showToast('クリップボードへのコピーに失敗しました');
  }
}

document.addEventListener('keydown', (e) => {
  const target = e.target as HTMLElement | null;
  const isTyping =
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    target instanceof HTMLSelectElement;

  if ((e.key === '/' && !isTyping) || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k')) {
    e.preventDefault();
    const isAdvSearch = !state.selectedArticleId && state.viewMode === 'search';
    const inp = document.getElementById(isAdvSearch ? 'adv-query' : 'kb-search-input') as HTMLInputElement | null;
    inp?.focus();
    inp?.select();
    return;
  }

  if (e.key === 'Escape') {
    if (closeImageLightbox()) {
      return;
    }
    if (closeSearchDropdown()) {
      return;
    }
    if (state.modal !== 'none') {
      state.modal = 'none';
      state.sosInitialSubject = '';
      renderModalOnly();
    } else if (state.createMenuOpen) {
      state.createMenuOpen = false;
      renderCreateMenuOnly();
    } else if (
      (document.activeElement?.id === 'kb-search-input' || document.activeElement?.id === 'adv-query') &&
      state.searchQuery
    ) {
      state.searchQuery = '';
      const hdrInp = document.getElementById('kb-search-input') as HTMLInputElement | null;
      if (hdrInp) hdrInp.value = '';
      const advInp = document.getElementById('adv-query') as HTMLInputElement | null;
      if (advInp) advInp.value = '';
      pushURLState(true);
      renderMainOnly();
    }
  }
});

document.addEventListener('click', (e) => {
  if (state.createMenuOpen) {
    state.createMenuOpen = false;
    renderCreateMenuOnly();
  }
  if (searchDropdownOpen && !(e.target as HTMLElement | null)?.closest('.header-search')) {
    closeSearchDropdown();
  }
});

window.addEventListener('popstate', () => {
  const hadArticle = state.selectedArticleId !== null;
  syncStateFromURL();
  const inp = document.getElementById('kb-search-input') as HTMLInputElement | null;
  if (inp && inp.value !== state.searchQuery) inp.value = state.searchQuery;
  if (state.selectedArticleId) {
    if (!hadArticle) savedListScrollY = window.scrollY || 0;
    void openArticle(state.selectedArticleId, false);
  } else {
    cleanupDetailWidgets();
    state.articleDetail = null;
    renderMainOnly();
    if (hadArticle) {
      window.scrollTo({ top: savedListScrollY, behavior: 'auto' });
    }
  }
});

syncStateFromURL();
void loadBoard();
