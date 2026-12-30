// This is the complete browser entry. DSH supplies React and its themed UI.
window.__ModuleLoader__.load({
  id: 'dsh-plugin-diffrail',
  factory(require) {
    const { createElement: h, Fragment, useState } = require('react')
    const { Menu, Tooltip, Toast, IconChevronDownOutlineRegular, IconWarningOutlineRegular } =
      require('@deepseek-ai/dsh-client-ui-primitives/client')
    const slot = 'sidebar.right.tab.files.actions'
    const ns = 'diffrail'
    const en = {
      review: 'Open Diffrail read-only', edit: 'Open Diffrail with editing', more: 'Diffrail options',
      stop: 'Stop Diffrail for this session', stopped: 'Diffrail stopped for this session.',
      busy: 'Opening Diffrail…', forbidden: 'Use the owner’s local DSH Web page.',
      workspace: 'Choose a local session with a working directory.',
      missing: 'Check the bundled Diffrail binary or the absolute DIFFRAIL_BIN path.',
      failed: 'Could not open Diffrail. Check Git, the repository and the installed Diffrail version.',
    }
    const zh = {
      review: '只读打开 Diffrail', edit: '打开可编辑的 Diffrail', more: 'Diffrail 选项',
      stop: '停止本会话的 Diffrail', stopped: '本会话的 Diffrail 已停止。',
      busy: '正在启动 Diffrail…', forbidden: '请在本机以所有者身份访问 DSH Web。',
      workspace: '请选择已设置工作目录的本机会话。',
      missing: '请检查随插件附带的 Diffrail，或将 DIFFRAIL_BIN 设为可执行文件的绝对路径。',
      failed: '无法打开 Diffrail。请检查 Git、仓库目录和 Diffrail 版本。',
    }
    const style = {
      display: 'inline-flex', alignItems: 'center', justifyContent: 'center', height: 24, padding: 0,
      background: 'none', color: 'var(--dsw-alias-label-primary)', cursor: 'pointer', border: 0,
    }
    function Button({ sessionId, hostId, t }) {
      const [open, setOpen] = useState(false)
      const [busy, setBusy] = useState(false)
      const [notice, setNotice] = useState(null)
      if (hostId !== undefined || !sessionId ||
          !['localhost', '127.0.0.1', '[::1]'].includes(window.location.hostname)) return null

      async function run(mode) {
        if (busy) return
        setOpen(false)
        setBusy(true)
        setNotice(null)
        try {
          const response = await fetch('/diffrail/open', {
            method: 'POST', mode: 'same-origin', credentials: 'same-origin', redirect: 'error',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ sessionId, mode }),
          })
          const { code } = await response.json()
          if (code !== 'opened') {
            setNotice(['stopped', 'forbidden', 'workspace', 'missing'].includes(code) ? code : 'failed')
          }
        } catch {
          setNotice('failed')
        } finally {
          setBusy(false)
        }
      }

      const label = t(busy ? 'busy' : 'review')
      const anchor = h('span', {
        style: { display: 'inline-flex', border: '1px solid var(--dsw-alias-border-l4)', borderRadius: 'var(--dsw-radius-sm)' },
      },
      h(Tooltip, { portal: true, label, delayMs: 350, side: 'bottom' },
        h('button', {
          type: 'button', style: { ...style, width: 25 }, 'aria-label': label, disabled: busy,
          'data-diffrail': 'review', onClick: () => run('review'),
        }, busy ? '…' : h('svg', { width: 16, height: 16, viewBox: '0 0 16 16', 'aria-hidden': true, fill: 'none', strokeWidth: 1.6 },
          h('path', { d: 'M1 5H6', stroke: '#dc6257' }),
          h('path', { d: 'M10 11H15M12.5 8.5v5', stroke: '#21a77b' }),
          h('path', { d: 'M8 2v12', stroke: 'currentColor', strokeWidth: 1.2 }),
        ))),
      h('button', {
        type: 'button', style: { ...style, width: 17 }, disabled: busy, 'aria-label': t('more'),
        'aria-expanded': open, 'aria-haspopup': 'menu', onClick: () => setOpen(value => !value),
      }, h(IconChevronDownOutlineRegular, { size: 11 })))

      return h(Fragment, null,
        h(Menu, {
          open, anchor, autoFocus: true, portal: true, dense: true, align: 'end',
          onClose: () => setOpen(false), onSelect: run,
          items: ['review', 'edit'].map(id => ({ id, label: t(id) })),
          footer: [{ id: 'stop', label: t('stop') }],
        }),
        notice && h(Toast, {
          text: t(notice), onDone: () => setNotice(null),
          tone: notice === 'stopped' ? 'success' : undefined, icon: h(IconWarningOutlineRegular),
        }))
    }
    return {
      inject: ['slots', 'locale'],
      apply(ctx) {
        ctx.effect(() => ctx.locale.register(ns, { en, zh }), 'diffrail: translations')
        ctx.slots.inject(slot, () => ctx.slots.register({ name: slot, id: ns, locale: ns, order: 5 }, Button))
      },
    }
  },
})
