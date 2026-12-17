import { chromium } from 'playwright-core'
import { strict as assert } from 'node:assert'
import { mkdir } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const artifacts = fileURLToPath(new URL('../../build/', import.meta.url))
const preview = new URL('../../out/TapSkip-Lab.html', import.meta.url).href
await mkdir(artifacts, { recursive: true })
const browser = await chromium.launch({
  executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium',
  headless: true,
})
const errors = []
try {
  for (const [name, width, height] of [
    ['desktop', 1280, 820],
    ['mobile', 390, 844],
  ]) {
    const context = await browser.newContext({ viewport: { width, height }, offline: true, locale: 'zh-CN' })
    const page = await context.newPage()
    page.setDefaultTimeout(6000)
    page.on('pageerror', (e) => {
      console.error(e.message)
      errors.push(e.message)
    })
    page.on('request', (r) => {
      if (/^https?:/.test(r.url())) errors.push('unexpected network')
    })
    const id = (value) => page.getByTestId(value)
    const button = (text) => page.getByRole('button', { name: text, exact: true })
    const state = async (phase) => {
      await page.locator(`[data-phase="${phase}"]`).waitFor()
      assert(
        await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
        `${name} overflow: ${phase}`,
      )
      assert.equal(await page.getByRole('alert').count(), 0)
    }
    const screen = async (label) =>
      page.screenshot({ path: `${artifacts}${name}-${label}.png`, fullPage: true, animations: 'disabled' })
    await page.goto(preview)
    try {
      await state('idle')
      await screen('home')
      assert(await id('connect-legacy').isDisabled())
      await button('收藏 我的手机').click()
      await id('favorites').click()
      assert.equal(await page.locator('.device').count(), 1)
      await id('devices').click()
      await page.getByRole('searchbox', { name: '搜索设备' }).fill('Android')
      assert.equal(await page.locator('.device').count(), 2)
      await id('connect-phone').click()
      await state('pending')
      assert.equal(await id('board').count(), 0)
      await id('allow').click()
      await state('view')
      assert(await button('点亮 5').isDisabled())
      await id('request').click()
      await state('requested')
      await button('保持仅查看').click()
      await state('view')
      await id('request').click()
      await id('grant').click()
      await state('control')
      await button('点亮 5').click()
      await page.getByText('点选 1 次').waitFor()
      const input = page.getByLabel('练习文字')
      await input.fill('你好，TapSkip')
      await input.press('Enter')
      await page.getByText('你好，TapSkip', { exact: true }).waitFor()
      await screen('control')
      await id('revoke').click()
      await state('view')
      assert(await button('点亮 1').isDisabled())
      assert.equal(await input.count(), 0)
      await id('stop').click()
      await state('ended')
      assert.equal(await id('board').count(), 0)
      await id('reverse').click()
      await state('pending')
      assert.match(await page.locator('.session-heading').innerText(), /我的手机.*此电脑/s)
      await id('allow').click()
      await state('view')
      assert(!(await page.locator('body').innerText()).includes('你好，TapSkip'))
      await id('request').click()
      await id('grant').click()
      await button('点亮 9').click()
      await id('disconnect').click()
      await state('ended')
      await page.getByText('连接已中断').waitFor()
      await button('返回我的设备').click()
      await id('share').click()
      await id('invite-studio').click()
      await button('暂不共享').click()
      await state('ended')
      await button('返回我的设备').click()
      await id('connect-tablet').click()
      await id('allow').click()
      await state('view')
      assert.equal(await id('request').count(), 0)
      await button('模拟对端退出').click()
      await button('返回我的设备').click()
      await id('connect-phone').click()
      await id('stop').click()
      await button('返回我的设备').click()
      await id('history').click()
      assert.equal(await page.locator('.log').count(), 5)
      await button('清空记录').click()
      assert.equal(await page.locator('.log').count(), 0)
      console.log(
        `PASS ${name} ${width}x${height}: inventory, five sessions, consent, reverse, revoke, text, end, disconnect, history`,
      )
    } catch (err) {
      console.error((await page.locator('body').innerText()).slice(0, 350))
      await screen('failure')
      throw err
    } finally {
      await context.close()
    }
  }
  assert.deepEqual(errors, [])
  console.log('PASS no network requests or page exceptions')
} finally {
  await browser.close()
}
