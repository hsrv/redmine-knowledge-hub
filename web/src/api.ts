import type {
  ArticleDetail,
  BoardData,
  CopilotPublicInfo,
  Journal,
  Reactions,
  SimilarCandidate,
} from './types';

/**
 * Resolves an app-relative path (e.g. "/api/board") against any IIS subpath
 * (e.g. "/kb/" -> "/kb/api/board", "/" -> "/api/board").
 */
export function resolveAppPath(path: string): string {
  if (!path.startsWith('/')) return path;
  const dir = window.location.pathname.replace(/\/[^/]*$/, '');
  if (dir && (path === dir || path.startsWith(`${dir}/`))) return path;
  return `${dir}${path}`;
}

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(resolveAppPath(url), {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
      ...(init?.headers || {}),
    },
  });
  const text = await res.text();
  let data: unknown = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text };
  }
  if (!res.ok) {
    const msg = (data as { error?: string })?.error || `HTTP ${res.status}`;
    throw new Error(msg);
  }
  return data as T;
}

export function fetchBoard(): Promise<BoardData> {
  return requestJSON<BoardData>('/api/board');
}

export function fetchArticleDetail(id: number): Promise<ArticleDetail> {
  return requestJSON<ArticleDetail>(`/api/articles/${id}`);
}

export function refreshCache(): Promise<{ refreshed: boolean }> {
  return requestJSON<{ refreshed: boolean }>('/api/refresh', { method: 'POST' });
}

export function toggleHelpful(
  id: number,
): Promise<{ added: boolean; reactions: Reactions; helpfulCount: number }> {
  return requestJSON(`/api/articles/${id}/react`, {
    method: 'POST',
    body: JSON.stringify({}),
  });
}

export function toggleFavoriteAPI(
  articleId: number,
): Promise<{ added: boolean; favorites: number[] }> {
  return requestJSON('/api/user/favorites', {
    method: 'POST',
    body: JSON.stringify({ articleId }),
  });
}

export function addComment(
  id: number,
  notes: string,
  resolveSos = false,
): Promise<{ journals: Journal[]; statusName: string; statusKind: string }> {
  return requestJSON(`/api/articles/${id}/comments`, {
    method: 'POST',
    body: JSON.stringify({ notes, resolveSos }),
  });
}

export function setArchived(
  id: number,
  archived: boolean,
): Promise<{ id: number; archived: boolean }> {
  return requestJSON(`/api/articles/${id}/archive`, {
    method: 'POST',
    body: JSON.stringify({ archived }),
  });
}

export function checkDuplicates(payload: {
  subject: string;
  description: string;
  limit?: number;
}): Promise<{ decisionModel: string; candidates: SimilarCandidate[] }> {
  return requestJSON('/api/articles/check-duplicates', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function createArticle(payload: {
  subject: string;
  description: string;
  kbType: string;
  isRoutine: boolean;
  emoji?: string;
}): Promise<{ id: number }> {
  return requestJSON('/api/articles', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export async function testApiConnection(): Promise<{ ok: boolean; message: string }> {
  try {
    const res = await requestJSON<{ status?: string }>('/api/health');
    return { ok: res.status === 'ok', message: res.status === 'ok' ? 'API 接続OK（REST 利用可能）' : '応答異常' };
  } catch (err) {
    return {
      ok: false,
      message: `接続失敗: ${err instanceof Error ? err.message : String(err)}`,
    };
  }
}

export function buildCopilotDeepLink(
  copilot: CopilotPublicInfo,
  prompt: string,
  agent?: string,
): string {
  const base = copilot.deepLinkBase || 'ghapp://session/new';
  const params = new URLSearchParams();
  params.set('prompt', prompt);
  if (agent && agent.trim() !== '') {
    params.set('agent', agent.trim());
  }
  const sep = base.includes('?') ? '&' : '?';
  return `${base}${sep}${params.toString()}`;
}
