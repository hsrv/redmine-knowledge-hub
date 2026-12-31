import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { parseArticleBody, type ParseOptions } from '../src/parser.ts';

const baseOpts: ParseOptions = {
  articleMap: {
    1001: {
      id: 1001,
      subject: 'リリース手順書',
      emoji: '🚀',
      kbType: '手順書',
      archived: false,
    },
  },
  redmineBaseUrl: 'https://redmine.example.local',
  articleMacroMap: {
    '10': 'https://docs.example.local/guide/10',
    '99': '//evil.example.com/phish',
  },
  attachments: [
    {
      id: 501,
      filename: 'arch.png',
      filesize: 12345,
      contentType: 'image/png',
      isPdf: false,
      isImage: true,
      isSkillZip: false,
      proxyUrl: '/api/attachments/501/arch.png',
    },
  ],
};

describe('parser.ts XSS sanitization', () => {
  const xssPayloads = [
    '<script>alert(1)</script>',
    '<img src=x onerror=alert(1)>',
    '<svg onload=alert(1)>',
    '[click](javascript:alert(1))',
    '[click](data:text/html,<script>alert(1)</script>)',
    '[click](vbscript:msgbox(1))',
    '[phish](//evil.example.com/login)',
    '[weird](https:javascript:alert(1))',
    '{{article(99)}}',
    '"click":javascript:alert(1)',
    '"click":data:text/html,evil',
    '{{collapse(<script>alert(1)</script>)\n<img src=x onerror=alert(1)>\n}}',
    '!{width:100px;background:url(javascript:alert(1))}arch.png!',
  ];

  for (const formatting of ['markdown', 'textile'] as const) {
    it(`blocks raw HTML and unsafe URL schemes in ${formatting} mode`, () => {
      for (const payload of xssPayloads) {
        const { html } = parseArticleBody(payload, { ...baseOpts, textFormatting: formatting });
        assert.doesNotMatch(html, /<script[\s>]/i, `raw <script> leaked for ${payload}`);
        assert.doesNotMatch(html, /<[^>]*\son(?:error|load)\s*=/i, `executable event handler leaked for ${payload}`);
        assert.doesNotMatch(html, /href\s*=\s*"\s*(?:javascript|data|vbscript):/i, `unsafe href leaked for ${payload}`);
        assert.doesNotMatch(html, /href\s*=\s*"\s*\/\//i, `protocol-relative href leaked for ${payload}`);
        assert.doesNotMatch(html, /href\s*=\s*"\s*https?:[^/]/i, `malformed http(s) href leaked for ${payload}`);
        assert.doesNotMatch(html, /style\s*=\s*"[^"]*url\(/i, `unsafe CSS url() leaked for ${payload}`);
      }
    });
  }
});

describe('parser.ts Redmine Textile full support', () => {
  const opts: ParseOptions = { ...baseOpts, textFormatting: 'textile' };

  it('renders headings h1-h3 and builds auto TOC even without {{toc}}', () => {
    const src = 'h1. 概要\n\n本文です。\n\nh2. 詳細手順\n\nh3. 注意点';
    const res = parseArticleBody(src, opts);
    assert.equal(res.hasTocMacro, false);
    assert.equal(res.headings.length, 3);
    assert.deepEqual(
      res.headings.map((h) => [h.level, h.text]),
      [
        [1, '概要'],
        [2, '詳細手順'],
        [3, '注意点'],
      ],
    );
    assert.match(res.html, /<h2 id="kb-h-1">概要<\/h2>/);
  });

  it('renders Textile links, bold, italic, strike, inline code', () => {
    const src = '詳しくは "公式ガイド":https://example.com/guide と *重要* _補足_ -削除- @cmd@ を参照。';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /<a[^>]*href="https:\/\/example\.com\/guide"[^>]*>公式ガイド<\/a>/);
    assert.match(html, /<strong>重要<\/strong>/);
    assert.match(html, /<em>補足<\/em>/);
    assert.match(html, /<del>削除<\/del>/);
    assert.match(html, /<code class="kb-inline-code">cmd<\/code>/);
  });

  it('renders Textile nested lists, blockquote, pre/code, and tables', () => {
    const src = [
      '* 親項目',
      '** 子項目',
      '# 番号1',
      '',
      'bq. 引用テキスト',
      '',
      '<pre><code class="powershell">',
      'Get-ChildItem',
      '</code></pre>',
      '',
      '|_. 項目 |_. 値 |',
      '| A | 100 |',
    ].join('\n');
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /<ul>/);
    assert.match(html, /<ol>/);
    assert.match(html, /<blockquote>/);
    assert.match(html, /<div class="kb-codeblock">/);
    assert.match(html, /<th>項目<\/th>/);
    assert.match(html, /<td>100<\/td>/);
  });

  it('renders Textile inline images with alignment, style whitelist, and thumbnail macro', () => {
    const src = '!>arch.png!\n\n!{width:320px}arch.png!\n\n{{thumbnail(arch.png, size=200)}}';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /src="\/api\/attachments\/501\/arch\.png"/);
    assert.match(html, /style="width:320px"/);
    assert.match(html, /kb-thumb-img/);
  });

  it('renders Textile color spans safely and blocks unsafe CSS', () => {
    const src = '%{color:red}注意% と %{background-color:#fef08a;font-weight:bold}強調% と %{background:url(javascript:alert(1))}危険%';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /<span style="color:red">注意<\/span>/);
    assert.match(html, /<span style="background-color:#fef08a;font-weight:bold">強調<\/span>/);
    assert.doesNotMatch(html, /javascript:/i);
    assert.doesNotMatch(html, /url\(/i);
  });

  it('renders Japanese inline Textile decorations and <notextile> without breaking identifiers', () => {
    const src = 'これは*重要*です。_補足_や-削除-や+下線+。変数 foo_bar_baz と cov-build。<notextile>*太字にしない* %{color:red}色なし%</notextile>';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /これは<strong>重要<\/strong>です/);
    assert.match(html, /<em>補足<\/em>/);
    assert.match(html, /<del>削除<\/del>/);
    assert.match(html, /<ins>下線<\/ins>/);
    assert.match(html, /foo_bar_baz/);
    assert.match(html, /cov-build/);
    assert.match(html, /\*太字にしない\* %\{color:red\}色なし%/);
  });
});

describe('parser.ts Markdown, macros, ticket links, and UNC paths', () => {
  const opts: ParseOptions = { ...baseOpts, textFormatting: 'markdown' };

  it('converts #ID ticket references and {{article(xx)}} macro', () => {
    const src = '詳細は #1001 と {{article(10)}} を参照。';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /href="\?article=1001"/);
    assert.match(html, /リリース手順書/);
    assert.match(html, /href="https:\/\/docs\.example\.local\/guide\/10"/);
  });

  it('renders {{collapse(...)}} as <details> and strips {{toc}}', () => {
    const src = '{{toc}}\n\n## セクション\n\n{{collapse(詳細を開く)\n中身です\n}}';
    const res = parseArticleBody(src, opts);
    assert.equal(res.hasTocMacro, true);
    assert.doesNotMatch(res.html, /\{\{toc\}\}/);
    assert.match(res.html, /<details class="kb-collapse"><summary>詳細を開く<\/summary>/);
  });

  it('renders UNC and file: URI path copy chips safely', () => {
    const src = '共有1: \\\\filesrv\\team\\release_v2\\手順.xlsx\n共有2: file://filesrv/team/docs/guide.pdf\n共有3: file://///filesrv/team/sub';
    const { html } = parseArticleBody(src, opts);
    assert.match(html, /data-copy-unc="\\\\filesrv\\team\\release_v2\\手順\.xlsx"/);
    assert.match(html, /data-copy-unc="\\\\filesrv\\team\\docs\\guide\.pdf"/);
    assert.match(html, /data-copy-unc="\\\\filesrv\\team\\sub"/);
  });
});
