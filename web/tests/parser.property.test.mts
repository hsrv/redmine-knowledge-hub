import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { parseArticleBody, type ParseOptions } from '../src/parser.ts';

// Deterministic xorshift32 PRNG for reproducible property-based testing
function makeRng(seed: number) {
  let x = seed >>> 0;
  return () => {
    x ^= x << 13;
    x ^= x >>> 17;
    x ^= x << 5;
    return (x >>> 0) / 0x100000000;
  };
}

const fragments = [
  'h1. 見出し1',
  'h2. 見出し2',
  '## Markdown見出し',
  '* リスト項目',
  '** ネスト項目',
  '# 番号付き',
  'bq. 引用文',
  '|_. A |_. B |\n| 1 | 2 |',
  '"リンク":https://example.com/a',
  '"危険":javascript:alert(1)',
  '"相対"://evil.example.com/x',
  '[md](javascript:alert(1))',
  '[md](//evil.example.com/y)',
  '[ok](https://example.com/ok)',
  '<script>alert(1)</script>',
  '<img src=x onerror=alert(1)>',
  '<svg/onload=alert(1)>',
  '<iframe src="javascript:alert(1)"></iframe>',
  '!>arch.png!',
  '!{width:200px;background:url(javascript:alert(1))}arch.png!',
  '{{toc}}',
  '{{collapse(開く)\n中身 <img src=x onerror=alert(1)>\n}}',
  '{{collapse(<script>x</script>)\n{{article(99)}}\n}}',
  '{{collapse(見出し入り)\n## 折りたたみ内見出し\nh2. Textile見出し\n}}',
  '{{collapse(閉じ忘れ\n本文そのまま',
  '@@CODEBLOCK_0@@ @@COLLAPSE_0@@',
  '{{thumbnail(arch.png, size=150)}}',
  '{{article(99)}}',
  '<pre><code class="ps1">\nGet-Item\n</code></pre>',
  '```js\nconst a = "<script>";\n```',
  '\\\\srv\\share\\file (1).txt',
  '#1001',
  '*太字* _斜体_ -打消- @code@',
];

const optsBase: ParseOptions = {
  articleMap: {
    1001: { id: 1001, subject: 'テスト記事', emoji: '📄', kbType: '手順書', archived: false },
  },
  redmineBaseUrl: 'https://redmine.example.local',
  articleMacroMap: {
    '10': 'https://docs.example.local/10',
    '99': '//evil.example.com/phish',
  },
  attachments: [
    {
      id: 1,
      filename: 'arch.png',
      filesize: 100,
      contentType: 'image/png',
      isPdf: false,
      isImage: true,
      isSkillZip: false,
      proxyUrl: '/api/attachments/1/arch.png',
    },
  ],
};

describe('parser.ts property-based fuzzing (400 random documents)', () => {
  it('never leaks executable HTML/XSS, never throws, and keeps TOC heading count consistent', () => {
    const rand = makeRng(20261222);
    for (const fmt of ['markdown', 'textile'] as const) {
      for (let i = 0; i < 200; i++) {
        const lines = 1 + Math.floor(rand() * 8);
        const docParts: string[] = [];
        for (let j = 0; j < lines; j++) {
          docParts.push(fragments[Math.floor(rand() * fragments.length)]);
        }
        const doc = docParts.join(rand() > 0.5 ? '\n\n' : '\n');
        const res = parseArticleBody(doc, { ...optsBase, textFormatting: fmt });

        assert.doesNotMatch(res.html, /<script[\s>]/i, `[${fmt}#${i}] <script> leaked in:\n${doc}`);
        assert.doesNotMatch(res.html, /<iframe[\s>]/i, `[${fmt}#${i}] <iframe> leaked in:\n${doc}`);
        assert.doesNotMatch(res.html, /<[^>]*\son[a-z]+\s*=/i, `[${fmt}#${i}] event handler leaked in:\n${doc}`);
        assert.doesNotMatch(
          res.html,
          /href\s*=\s*"\s*(?:javascript:|data:|vbscript:|\/\/)/i,
          `[${fmt}#${i}] unsafe href leaked in:\n${doc}`,
        );
        assert.doesNotMatch(res.html, /style\s*=\s*"[^"]*url\(/i, `[${fmt}#${i}] CSS url() leaked in:\n${doc}`);

        // Heading TOC consistency invariant
        const renderedHeadingIds = res.html.match(/id="kb-h-\d+"/g) || [];
        assert.equal(
          res.headings.length,
          renderedHeadingIds.length,
          `[${fmt}#${i}] TOC heading count (${res.headings.length}) != rendered heading IDs (${renderedHeadingIds.length}) for:\n${doc}`,
        );
      }
    }
  });
});
