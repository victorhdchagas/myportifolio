// Suíte de testes E2E + auditoria de build para victorhugo.info.
// Usa apenas node:test (stdlib), o binário Go real (signaling/) e Puppeteer.
// Uso: pnpm test (requer dist/ gerado por `pnpm build`).
import assert from 'node:assert/strict'
import { spawn, execFileSync } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import test, { after, before, describe } from 'node:test'
import { fileURLToPath } from 'node:url'
import puppeteer from 'puppeteer'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const rootDir = path.join(__dirname, '..')
const distDir = path.join(rootDir, 'dist')
const signalingDir = path.join(rootDir, 'signaling')

const TEST_WA_PHONE = '5521999990000'
const TEST_ADMIN_PASS = 'senha-e2e-forte-123'

function findBrowserExecutable() {
  const candidates = [
    process.env.PUPPETEER_EXECUTABLE_PATH,
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
  ].filter(Boolean)
  for (const p of candidates) {
    if (fs.existsSync(p)) return p
  }
  return undefined
}

function walkFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) walkFiles(full, out)
    else out.push(full)
  }
  return out
}

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.ico': 'image/x-icon',
  '.xml': 'application/xml; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.mp3': 'audio/mpeg',
  '.txt': 'text/plain; charset=utf-8',
}

function startStaticAndProxyServer(goPort) {
  return new Promise((resolve) => {
    const server = http.createServer((req, res) => {
      const urlObj = new URL(req.url || '/', 'http://127.0.0.1')
      const pathname = decodeURIComponent(urlObj.pathname)

      if (
        pathname.startsWith('/api/') ||
        pathname.startsWith('/tapin/admin/api/') ||
        pathname.startsWith('/reuniao/admin/api/')
      ) {
        const proxyReq = http.request(
          {
            hostname: '127.0.0.1',
            port: goPort,
            path: req.url,
            method: req.method,
            headers: {
              ...req.headers,
              'x-real-ip': '177.42.10.20',
            },
          },
          (proxyRes) => {
            res.writeHead(proxyRes.statusCode || 502, proxyRes.headers)
            proxyRes.pipe(res)
          }
        )
        proxyReq.on('error', () => {
          res.writeHead(502)
          res.end('bad gateway')
        })
        req.pipe(proxyReq)
        return
      }

      const candidates = [
        path.join(distDir, pathname),
        path.join(distDir, pathname, 'index.html'),
      ]
      let target = null
      for (const c of candidates) {
        if (
          c.startsWith(distDir) &&
          fs.existsSync(c) &&
          fs.statSync(c).isFile()
        ) {
          target = c
          break
        }
      }

      if (!target) {
        const notFound = path.join(distDir, '404.html')
        res.writeHead(404, { 'Content-Type': 'text/html; charset=utf-8' })
        res.end(fs.existsSync(notFound) ? fs.readFileSync(notFound) : '404')
        return
      }

      const ext = path.extname(target).toLowerCase()
      const stat = fs.statSync(target)
      res.writeHead(200, {
        'Content-Type': MIME[ext] || 'application/octet-stream',
        'Content-Length': stat.size,
      })
      fs.createReadStream(target).pipe(res)
    })
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      resolve({ server, port: addr.port })
    })
  })
}

async function waitForHealth(port, timeoutMs = 8000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`http://127.0.0.1:${port}/reuniao/admin/api/status`)
      if (r.ok) return
    } catch {}
    await new Promise((r) => setTimeout(r, 100))
  }
  throw new Error('Servidor Go não respondeu a tempo')
}

describe('Build estático (dist/) — SEO, privacidade e integridade', () => {
  test('dist/ existe e contém artefatos SEO essenciais', () => {
    assert.ok(fs.existsSync(distDir), 'dist/ ausente — rode pnpm build antes')
    for (const rel of [
      'index.html',
      '404.html',
      'sitemap.xml',
      'feed.xml',
      'robots.txt',
      'og-image.png',
      'og-tapin.png',
      'tapin-icon.svg',
      'tapin/index.html',
      'tapin/admin/index.html',
      'adrift-notes/index.html',
      'projects/publiquei/index.html',
    ]) {
      assert.ok(
        fs.existsSync(path.join(distDir, rel)),
        `arquivo esperado ausente em dist/: ${rel}`
      )
    }
  })

  test('nenhum número de WhatsApp privado vaza no build estático', () => {
    const files = walkFiles(distDir).filter((f) =>
      /\.(html|js|css|xml|json|txt)$/i.test(f)
    )
    const leakRe = /wa\.me\/\d+|99563[\s-]?4014|5521995634014/i
    for (const file of files) {
      const content = fs.readFileSync(file, 'utf8')
      assert.equal(
        leakRe.test(content),
        false,
        `possível vazamento de WhatsApp em ${path.relative(distDir, file)}`
      )
    }
  })

  test('sitemap.xml inclui apenas páginas públicas indexáveis', () => {
    const sitemap = fs.readFileSync(path.join(distDir, 'sitemap.xml'), 'utf8')
    assert.match(sitemap, /https:\/\/victorhugo\.info\/<\/loc>/)
    assert.match(sitemap, /\/projects\/publiquei\//)
    assert.match(sitemap, /\/adrift-notes\//)
    assert.doesNotMatch(sitemap, /\/tapin\//)
    assert.doesNotMatch(sitemap, /\/reuniao\//)
    assert.doesNotMatch(sitemap, /\/404\//)
    assert.doesNotMatch(sitemap, /\/projects\/walletr\//)
  })

  test('feed.xml é RSS 2.0 válido com notas publicadas', () => {
    const feed = fs.readFileSync(path.join(distDir, 'feed.xml'), 'utf8')
    assert.match(feed, /<rss version="2\.0"/)
    assert.match(feed, /<title>Adrift Notes — Victor Hugo<\/title>/)
    assert.match(feed, /<item>/)
    assert.match(feed, /https:\/\/victorhugo\.info\/adrift-notes\//)
  })

  test('JSON-LD e OG tags presentes na Home, Adrift Notes e /tapin', () => {
    const home = fs.readFileSync(path.join(distDir, 'index.html'), 'utf8')
    assert.match(home, /"@type":"Person"/)
    assert.match(home, /"@type":"WebSite"/)
    assert.match(home, /https:\/\/victorhugo\.info\/og-image\.png/)

    const tapin = fs.readFileSync(
      path.join(distDir, 'tapin/index.html'),
      'utf8'
    )
    assert.match(tapin, /https:\/\/victorhugo\.info\/og-tapin\.png/)
    assert.match(tapin, /name="robots" content="noindex, nofollow"/)

    const note = fs.readFileSync(
      path.join(distDir, 'adrift-notes/sobre-conexoes-ssh/index.html'),
      'utf8'
    )
    assert.match(note, /"@type":"BlogPosting"/)
  })
})

describe('E2E no Chromium com servidor Go real', () => {
  let tmpDir
  let goProc
  let proxyServer
  let baseUrl
  let browser

  before(async () => {
    const baseTmp = fs.existsSync('/tmp/opencode')
      ? '/tmp/opencode'
      : os.tmpdir()
    tmpDir = fs.mkdtempSync(path.join(baseTmp, 'portfolio-e2e-'))
    const goBin = path.join(tmpDir, 'signaling')

    execFileSync('go', ['build', '-o', goBin, '.'], {
      cwd: signalingDir,
      stdio: 'pipe',
    })

    // Escolhe uma porta livre para o Go
    const probe = http.createServer()
    await new Promise((r) => probe.listen(0, '127.0.0.1', r))
    const goPort = probe.address().port
    await new Promise((r) => probe.close(r))

    goProc = spawn(
      goBin,
      ['-addr', `127.0.0.1:${goPort}`, '-data', path.join(tmpDir, 'data')],
      {
        cwd: signalingDir,
        env: {
          ...process.env,
          PORTFOLIO_WHATSAPP: TEST_WA_PHONE,
        },
        stdio: 'pipe',
      }
    )

    await waitForHealth(goPort)

    const started = await startStaticAndProxyServer(goPort)
    proxyServer = started.server
    baseUrl = `http://127.0.0.1:${started.port}`

    browser = await puppeteer.launch({
      headless: true,
      executablePath: findBrowserExecutable(),
      args: ['--no-sandbox', '--disable-setuid-sandbox'],
    })
  })

  after(async () => {
    if (browser) await browser.close()
    if (proxyServer) await new Promise((r) => proxyServer.close(r))
    if (goProc && !goProc.killed) goProc.kill('SIGTERM')
    if (tmpDir) fs.rmSync(tmpDir, { recursive: true, force: true })
  })

  async function newCleanPage(viewport = { width: 1280, height: 800 }) {
    const page = await browser.newPage()
    await page.setViewport(viewport)
    // User-Agent normal (sem "HeadlessChrome", que o filtro anti-bot do CRM ignora de propósito)
    await page.setUserAgent(
      'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36'
    )
    const errors = []
    page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`))
    page.on('console', (m) => {
      if (m.type() === 'error') errors.push(`console.error: ${m.text()}`)
    })
    return { page, errors }
  }

  test('Home: tema escuro sem flash, zero overflow (desktop e mobile) e WhatsApp protegido', async () => {
    const { page, errors } = await newCleanPage({ width: 1280, height: 800 })
    await page.goto(`${baseUrl}/`, { waitUntil: 'networkidle0' })

    // Ativa dark mode e recarrega para validar aplicação antes do primeiro paint
    await page.evaluate(() => localStorage.setItem('theme', 'dark'))
    await page.reload({ waitUntil: 'networkidle0' })

    const check = await page.evaluate(() => ({
      theme: document.documentElement.getAttribute('data-theme'),
      colorScheme: document.documentElement.style.colorScheme,
      overflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    }))
    assert.equal(check.theme, 'dark')
    assert.equal(check.colorScheme, 'dark')
    assert.equal(check.overflow, 0, 'overflow horizontal na Home desktop')

    // Mobile 375px
    await page.setViewport({ width: 375, height: 812 })
    const mobileOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth
    )
    assert.equal(mobileOverflow, 0, 'overflow horizontal na Home mobile')

    // Intercepta window.open e testa clique no botão WhatsApp da seção Contato
    await page.evaluate(() => {
      window.__openedUrl = ''
      window.open = (u) => {
        window.__openedUrl = String(u || '')
        return null
      }
    })
    await page.click('#whatsapp-btn')
    await page.waitForFunction(() => Boolean(window.__openedUrl), {
      timeout: 5000,
    })
    const opened = await page.evaluate(() => window.__openedUrl)
    assert.ok(
      opened.startsWith(`https://wa.me/${TEST_WA_PHONE}`),
      `URL de WhatsApp inesperada: ${opened}`
    )

    assert.deepEqual(errors, [])
    await page.close()
  })

  test('Adrift Notes: filtro de tags, página de artigo com velocidade de áudio e prev/next', async () => {
    const { page, errors } = await newCleanPage({ width: 1280, height: 800 })
    await page.goto(`${baseUrl}/adrift-notes/`, { waitUntil: 'networkidle0' })

    const totalCards = await page.evaluate(
      () => document.querySelectorAll('.article-card:not([hidden])').length
    )
    assert.ok(totalCards >= 2, 'esperava ao menos 2 notas publicadas')

    // Clica na primeira tag específica (segundo botão .filter-pill)
    const chosenTag = await page.evaluate(() => {
      const btn = document.querySelectorAll('.filter-pill')[1]
      btn?.click()
      return btn?.getAttribute('data-tag') || ''
    })
    assert.ok(chosenTag, 'esperava ao menos uma tag de filtro')
    const filteredCards = await page.evaluate(
      () => document.querySelectorAll('.article-card:not([hidden])').length
    )
    assert.ok(filteredCards >= 1 && filteredCards <= totalCards)
    assert.ok(
      page.url().includes(`tag=${encodeURIComponent(chosenTag)}`),
      'URL deve refletir ?tag='
    )

    // Abre uma nota e verifica áudio + velocidade + navegação
    await page.goto(`${baseUrl}/adrift-notes/sobre-conexoes-ssh/`, {
      waitUntil: 'load',
    })
    await page.click('.speed-btn[data-rate="1.5"]')
    const articleCheck = await page.evaluate(() => ({
      rate: document.getElementById('article-audio')?.playbackRate,
      hasNav: document.querySelectorAll('.adjacent-card').length >= 1,
      overflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    }))
    assert.equal(articleCheck.rate, 1.5)
    assert.equal(articleCheck.hasNav, true)
    assert.equal(articleCheck.overflow, 0)

    assert.deepEqual(errors, [])
    await page.close()
  })

  test('Projeto /projects/publiquei/ e página 404 real', async () => {
    const { page, errors } = await newCleanPage({ width: 1280, height: 800 })
    await page.goto(`${baseUrl}/projects/publiquei/`, {
      waitUntil: 'networkidle0',
    })
    const proj = await page.evaluate(() => ({
      hasLegacyDock: Boolean(document.getElementById('navmenu')),
      hasCta: Boolean(document.querySelector('.project-cta-box')),
      overflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    }))
    assert.equal(proj.hasLegacyDock, false)
    assert.equal(proj.hasCta, true)
    assert.equal(proj.overflow, 0)

    const resp404 = await page.goto(`${baseUrl}/rota-inexistente-xyz`, {
      waitUntil: 'networkidle0',
    })
    assert.equal(resp404.status(), 404)
    const bodyText = await page.evaluate(() => document.body.innerText)
    assert.match(bodyText, /ERRO 404/)

    // Ignora apenas o console.error natural do status 404 do próprio navegador
    const realErrors = errors.filter((e) => !e.includes('404'))
    assert.deepEqual(realErrors, [])
    await page.close()
  })

  test('Funil completo do TapIn (/tapin?l=padaria-sol -> /tapin/admin -> QR, status, CSV)', async () => {
    const { page, errors } = await newCleanPage({ width: 375, height: 812 })

    // 1. Visita /tapin?l=padaria-sol (dispara POST /api/crm/visit + GET /api/public/projects/tapin/stats)
    const visitDone = page.waitForResponse(
      (r) => r.url().includes('/api/crm/visit') && r.status() === 200
    )
    await page.goto(`${baseUrl}/tapin?l=padaria-sol`, {
      waitUntil: 'networkidle0',
    })
    await visitDone

    // Valida zero overflow no /tapin mobile + simulador de 10s
    const tapinMobileOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth
    )
    assert.equal(tapinMobileOverflow, 0, 'overflow horizontal no /tapin mobile')

    await page.click('.sim-tab[data-niche="farmacia"]')
    await page.type('#sim-store-input', 'Hello Pets')
    const simState = await page.evaluate(() => ({
      sender: document.getElementById('sim-sender')?.textContent,
      body: document.getElementById('sim-body')?.textContent,
    }))
    assert.equal(simState.sender, 'Hello Pets')
    assert.match(simState.body || '', /remédio/i)

    // Clica em WhatsApp no /tapin (envia storeName voluntário)
    await page.evaluate(() => {
      window.__tapinZap = ''
      window.open = (u) => {
        window.__tapinZap = String(u || '')
        return null
      }
    })
    await page.click('#zap-btn')
    await page.waitForFunction(() => Boolean(window.__tapinZap), {
      timeout: 5000,
    })
    const tapinZap = await page.evaluate(() => window.__tapinZap)
    assert.ok(tapinZap.startsWith(`https://wa.me/${TEST_WA_PHONE}`))
    assert.match(new URL(tapinZap).searchParams.get('text') || '', /Hello Pets/)

    // 2. Abre /tapin/admin no celular (375px), faz setup inicial e opera o painel
    await page.goto(`${baseUrl}/tapin/admin/`, { waitUntil: 'networkidle0' })
    await page.waitForSelector('#setup-view:not([hidden])')
    await page.type('#setup-pass', TEST_ADMIN_PASS)
    await page.type('#setup-pass2', TEST_ADMIN_PASS)
    await page.click('#setup-form button[type="submit"]')
    await page.waitForSelector('#panel-view:not([hidden])')
    await page.waitForFunction(
      () => Number(document.getElementById('k-views')?.textContent || '0') >= 1
    )

    // Cria link de loja na rua
    await page.type('#link-slug', 'cafe-centro')
    await page.type('#link-label', 'Café do Centro')
    await page.type('#link-notes', 'Entreguei cartão na segunda')
    await page.click('#new-link-form button[type="submit"]')
    await page.waitForSelector('.link-card[data-slug="cafe-centro"]')

    // Atualiza status da loja para negociando
    await page.select(
      '.link-card[data-slug="cafe-centro"] select',
      'negociando'
    )
    await page.click(
      '.link-card[data-slug="cafe-centro"] .link-edit-form button[type="submit"]'
    )
    await page.waitForFunction(() =>
      (document.getElementById('panel-ok')?.textContent || '').includes(
        'cafe-centro'
      )
    )

    // Abre modal de QR Code e valida carregamento da imagem SVG
    await page.click('.link-card[data-slug="cafe-centro"] button')
    await page.waitForSelector('#qr-modal:not([hidden])')
    await page.waitForFunction(() => {
      const img = document.querySelector('#qr-stage img')
      return Boolean(img && img.complete && img.naturalWidth > 0)
    })
    await page.click('#qr-close')

    // Confirma exportação CSV usando a sessão autenticada do browser
    const csvText = await page.evaluate(async () => {
      const r = await fetch('/tapin/admin/api/export.csv?type=links&days=0')
      return r.ok ? await r.text() : ''
    })
    assert.match(csvText, /cafe-centro/)
    assert.match(csvText, /negociando/)

    // Filtro de período "Hoje"
    await page.click('.period-btn[data-days="1"]')
    await page.waitForFunction(
      () => Number(document.getElementById('k-views')?.textContent || '0') >= 1
    )

    // Incrementa métrica pública do TapIn (+1) e confirma atualização ao vivo em /tapin
    await page.waitForSelector('.link-card[data-metric-slug="tapin"]')
    await page.click('.link-card[data-metric-slug="tapin"] button:nth-of-type(2)')
    await page.waitForFunction(() =>
      (document.getElementById('panel-ok')?.textContent || '').includes('1 comércios')
    )

    // Zero overflow horizontal no admin em 375px
    const adminOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth
    )
    assert.equal(adminOverflow, 0, 'overflow horizontal no /tapin/admin mobile')

    // Reabre /tapin e confirma badge ao vivo "1 de 10 comércios"
    await page.goto(`${baseUrl}/tapin`, { waitUntil: 'networkidle0' })
    await page.waitForFunction(() =>
      (document.getElementById('founder-text')?.textContent || '').includes('1 de 10')
    )

    assert.deepEqual(errors, [])
    await page.close()
  })
})
