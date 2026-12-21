import * as pdfjsLib from 'pdfjs-dist';
import pdfWorkerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { icons } from './icons';

// Self-hosted worker bundled by Vite (zero external CDN dependency for air-gapped LAN).
pdfjsLib.GlobalWorkerOptions.workerSrc = pdfWorkerUrl;

export interface PdfSlideController {
  destroy: () => void;
}

type ViewMode = 'slide' | 'scroll';

/**
 * Mounts an interactive PDF viewer inside `container` with:
 * - Strict security options (`isEvalSupported: false`, `enableScripting: false`)
 * - Selectable / Ctrl+F searchable TextLayer overlay
 * - Slide mode / Continuous vertical scroll mode toggle
 * - Zoom controls and fullscreen toggle
 */
export async function mountPdfSlideViewer(
  container: HTMLElement,
  pdfUrl: string,
  filename: string,
): Promise<PdfSlideController> {
  container.innerHTML = `
    <div class="pdf-viewer" tabindex="0">
      <div class="pdf-toolbar">
        <div class="pdf-title">${icons.file()} ${escapeText(filename)}</div>
        <div class="pdf-controls">
          <button type="button" class="btn" data-pdf-mode title="スライド / 縦スクロール切替">縦スクロール</button>
          <button type="button" class="btn" data-pdf-zoom-out title="縮小">−</button>
          <span class="pdf-page-indicator tabular" data-pdf-zoom-label>100%</span>
          <button type="button" class="btn" data-pdf-zoom-in title="拡大">＋</button>
          <button type="button" class="btn" data-pdf-prev disabled>${icons.chevronLeft()} 前へ</button>
          <span class="pdf-page-indicator tabular" data-pdf-indicator>読込中...</span>
          <button type="button" class="btn" data-pdf-next disabled>次へ ${icons.chevronRight()}</button>
          <button type="button" class="btn" data-pdf-fullscreen title="全画面切替">${icons.maximize()}</button>
          <a class="btn" href="${escapeAttr(pdfUrl.replace('?inline=1', ''))}" download title="保存">${icons.download()}</a>
        </div>
      </div>
      <div class="pdf-stage" data-pdf-stage></div>
      <div class="pdf-hint">テキスト選択・コピー・Ctrl+F 検索対応 ／ 左右キーでページ移動</div>
    </div>
  `;

  const viewerEl = container.querySelector('.pdf-viewer') as HTMLElement;
  const stageEl = container.querySelector('[data-pdf-stage]') as HTMLElement;
  const modeBtn = container.querySelector('[data-pdf-mode]') as HTMLButtonElement;
  const zoomOutBtn = container.querySelector('[data-pdf-zoom-out]') as HTMLButtonElement;
  const zoomInBtn = container.querySelector('[data-pdf-zoom-in]') as HTMLButtonElement;
  const zoomLabel = container.querySelector('[data-pdf-zoom-label]') as HTMLElement;
  const prevBtn = container.querySelector('[data-pdf-prev]') as HTMLButtonElement;
  const nextBtn = container.querySelector('[data-pdf-next]') as HTMLButtonElement;
  const fsBtn = container.querySelector('[data-pdf-fullscreen]') as HTMLButtonElement;
  const indicator = container.querySelector('[data-pdf-indicator]') as HTMLElement;

  let destroyed = false;
  let currentPage = 1;
  let totalPages = 1;
  let mode: ViewMode = 'slide';
  let zoomFactor = 1.0;
  let pdfDoc: pdfjsLib.PDFDocumentProxy | null = null;
  let scrollObserver: IntersectionObserver | null = null;
  let resizeTimer: number | null = null;
  let renderSeq = 0;

  const renderSinglePageNode = async (pageNum: number): Promise<HTMLElement | null> => {
    if (!pdfDoc || destroyed) return null;
    const page = await pdfDoc.getPage(pageNum);
    if (destroyed) return null;

    const baseViewport = page.getViewport({ scale: 1 });
    const stageWidth = Math.max(300, (stageEl.clientWidth || 700) - 48);
    const fitScale = Math.min(1.8, stageWidth / baseViewport.width);
    const cssScale = fitScale * zoomFactor;
    const dpr = window.devicePixelRatio || 1;
    const cssViewport = page.getViewport({ scale: cssScale });
    const canvasViewport = page.getViewport({ scale: cssScale * dpr });

    const pageWrap = document.createElement('div');
    pageWrap.className = 'pdf-page-wrap';
    pageWrap.style.width = `${Math.floor(cssViewport.width)}px`;
    pageWrap.style.height = `${Math.floor(cssViewport.height)}px`;

    const canvas = document.createElement('canvas');
    canvas.className = 'pdf-canvas';
    canvas.width = Math.floor(canvasViewport.width);
    canvas.height = Math.floor(canvasViewport.height);
    canvas.style.width = `${Math.floor(cssViewport.width)}px`;
    canvas.style.height = `${Math.floor(cssViewport.height)}px`;
    pageWrap.appendChild(canvas);

    const ctx = canvas.getContext('2d');
    if (ctx) {
      await page.render({ canvasContext: ctx, canvas, viewport: canvasViewport }).promise;
    }

    // Mount selectable & searchable TextLayer
    const textLayerDiv = document.createElement('div');
    textLayerDiv.className = 'pdf-text-layer';
    textLayerDiv.style.setProperty('--scale-factor', String(cssScale));
    pageWrap.appendChild(textLayerDiv);

    try {
      const textContent = await page.getTextContent();
      const TextLayerCtor = (pdfjsLib as unknown as {
        TextLayer?: new (opts: {
          textContentSource: unknown;
          container: HTMLElement;
          viewport: unknown;
        }) => { render: () => Promise<void> };
      }).TextLayer;
      if (TextLayerCtor && !destroyed) {
        const tl = new TextLayerCtor({
          textContentSource: textContent,
          container: textLayerDiv,
          viewport: cssViewport,
        });
        await tl.render();
      }
    } catch {
      // Fallback: canvas remains readable even if TextLayer fails on a scanned PDF
    }

    return pageWrap;
  };

  const renderView = async () => {
    if (!pdfDoc || destroyed) return;
    const seq = ++renderSeq;
    if (scrollObserver) {
      scrollObserver.disconnect();
      scrollObserver = null;
    }
    zoomLabel.textContent = `${Math.round(zoomFactor * 100)}%`;
    modeBtn.textContent = mode === 'slide' ? '縦スクロール' : 'スライド表示';
    prevBtn.style.display = mode === 'slide' ? '' : 'none';
    nextBtn.style.display = mode === 'slide' ? '' : 'none';

    stageEl.className = mode === 'scroll' ? 'pdf-stage pdf-stage-scroll' : 'pdf-stage';
    stageEl.innerHTML = '';

    if (mode === 'slide') {
      indicator.textContent = `${currentPage} / ${totalPages}`;
      prevBtn.disabled = currentPage <= 1;
      nextBtn.disabled = currentPage >= totalPages;
      const node = await renderSinglePageNode(currentPage);
      if (node && !destroyed && seq === renderSeq) stageEl.appendChild(node);
    } else {
      indicator.textContent = `全 ${totalPages} ページ`;
      // Estimate placeholder height from page 1 so scrollbar & lazy loading stay smooth.
      const firstNode = await renderSinglePageNode(1);
      if (!firstNode || destroyed || seq !== renderSeq) return;
      const estW = firstNode.style.width || '600px';
      const estH = firstNode.style.height || '820px';
      stageEl.appendChild(firstNode);

      if (totalPages <= 1) return;

      const slots = new Map<Element, number>();
      const rendered = new Set<number>([1]);
      scrollObserver = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            if (!entry.isIntersecting || destroyed || seq !== renderSeq) continue;
            const pageNum = slots.get(entry.target);
            if (!pageNum || rendered.has(pageNum)) continue;
            rendered.add(pageNum);
            scrollObserver?.unobserve(entry.target);
            void renderSinglePageNode(pageNum).then((node) => {
              if (node && !destroyed && seq === renderSeq && entry.target.parentElement) {
                entry.target.replaceWith(node);
              }
            });
          }
        },
        { root: stageEl, rootMargin: '400px 0px' },
      );

      for (let p = 2; p <= totalPages; p++) {
        const placeholder = document.createElement('div');
        placeholder.className = 'pdf-page-wrap pdf-page-placeholder';
        placeholder.style.width = estW;
        placeholder.style.height = estH;
        placeholder.textContent = `${p} / ${totalPages}`;
        stageEl.appendChild(placeholder);
        slots.set(placeholder, p);
        scrollObserver.observe(placeholder);
      }
    }
  };

  const goPrev = () => {
    if (mode === 'slide' && currentPage > 1) {
      currentPage--;
      void renderView();
    }
  };
  const goNext = () => {
    if (mode === 'slide' && currentPage < totalPages) {
      currentPage++;
      void renderView();
    }
  };

  prevBtn.addEventListener('click', goPrev);
  nextBtn.addEventListener('click', goNext);
  modeBtn.addEventListener('click', () => {
    mode = mode === 'slide' ? 'scroll' : 'slide';
    void renderView();
  });
  zoomOutBtn.addEventListener('click', () => {
    zoomFactor = Math.max(0.6, Math.round((zoomFactor - 0.15) * 100) / 100);
    void renderView();
  });
  zoomInBtn.addEventListener('click', () => {
    zoomFactor = Math.min(2.0, Math.round((zoomFactor + 0.15) * 100) / 100);
    void renderView();
  });
  fsBtn.addEventListener('click', () => {
    if (document.fullscreenElement) {
      void document.exitFullscreen();
    } else {
      void viewerEl.requestFullscreen?.();
    }
  });

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return;
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      goPrev();
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      goNext();
    }
  };
  viewerEl.addEventListener('keydown', onKeyDown);

  const onResize = () => {
    if (resizeTimer !== null) window.clearTimeout(resizeTimer);
    resizeTimer = window.setTimeout(() => {
      resizeTimer = null;
      if (pdfDoc && !destroyed) void renderView();
    }, 150);
  };
  window.addEventListener('resize', onResize);

  try {
    const docOpts: Record<string, unknown> = {
      url: pdfUrl,
      isEvalSupported: false,
      enableScripting: false,
    };
    const loadingTask = pdfjsLib.getDocument(docOpts as Parameters<typeof pdfjsLib.getDocument>[0]);
    pdfDoc = await loadingTask.promise;
    if (destroyed) {
      await destroyPdfDoc(pdfDoc);
      return { destroy: () => {} };
    }
    totalPages = pdfDoc.numPages;
    await renderView();
  } catch (err) {
    indicator.textContent = `PDF読込失敗: ${err instanceof Error ? err.message : String(err)}`;
  }

  return {
    destroy: () => {
      destroyed = true;
      if (scrollObserver) {
        scrollObserver.disconnect();
        scrollObserver = null;
      }
      if (resizeTimer !== null) {
        window.clearTimeout(resizeTimer);
        resizeTimer = null;
      }
      viewerEl.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('resize', onResize);
      if (pdfDoc) {
        void destroyPdfDoc(pdfDoc);
        pdfDoc = null;
      }
    },
  };
}

async function destroyPdfDoc(doc: pdfjsLib.PDFDocumentProxy): Promise<void> {
  const maybe = doc as unknown as { destroy?: () => Promise<void>; cleanup?: () => Promise<void> };
  if (typeof maybe.destroy === 'function') {
    await maybe.destroy();
  } else if (typeof maybe.cleanup === 'function') {
    await maybe.cleanup();
  }
}

function escapeText(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function escapeAttr(s: string): string {
  return escapeText(s).replace(/"/g, '&quot;');
}
