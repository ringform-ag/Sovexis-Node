// ========== Sovexis Node · GUI ==========
// Phase 1: 仪表盘 + 服务开关 + 托盘 + 快速操作

(function () {
  'use strict';

  // ── 状态 ──
  const state = {
    running: false,
    currentPage: 'dashboard',
    uptime: '--',
    port: 8100,
    services: {},
    logs: [],
    logFilter: 'all',
  };

  // ── Backend bridge ──
  // Wails 在运行时将 app.go 的方法注入到 window.go.main.App

  function callBackend(method, ...args) {
    if (window.go && window.go.main && window.go.main.App && window.go.main.App[method]) {
      return window.go.main.App[method](...args);
    }
    console.warn('[GUI] Backend not available:', method);
    return Promise.resolve(null);
  }

  // ── DOM 引用 ──
  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => document.querySelectorAll(sel);

  // ── 导航切换 ──
  function initNavigation() {
    $$('.nav-item').forEach(btn => {
      btn.addEventListener('click', () => {
        $$('.nav-item').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        const page = btn.dataset.page;
        $$('.page').forEach(p => p.classList.remove('active'));
        $(`#page-${page}`).classList.add('active');
        state.currentPage = page;
        if (page === 'network') refreshNetworkPage();
        if (page === 'settings') refreshSettingsPage();
        if (page === 'dashboard') refreshDashboard();
      });
    });
  }

  // ── 仪表盘刷新 ──
  async function refreshDashboard() {
    const status = await callBackend('GetNodeStatus');
    const services = await callBackend('GetServices');

    updateStatusCard(status);
    updateServicesList(services || {});
    updateFooter(status);
  }

  function updateStatusCard(status) {
    if (!status) return;
    state.running = status.running;
    state.uptime = status.uptime || '--';
    state.port = status.port || 8100;

    const dot = $('#status-indicator .status-dot');
    const text = $('#status-indicator .status-text');
    dot.className = 'status-dot';
    if (status.running) {
      dot.classList.add('running');
      text.textContent = '运行中';
    } else {
      dot.classList.add('stopped');
      text.textContent = '已停止';
    }
    $('#uptime-value').textContent = status.uptime || '--';
    $('#device-count').textContent = status.deviceCount || 0;
    $('#storage-dir').textContent = status.dataDir || '--';
  }

  function updateFooter(status) {
    if (!status) return;
    const d = $('#footer-dot');
    d.className = 'status-dot-sm';
    d.classList.add(status.running ? 'running' : 'stopped');
    $('#footer-status-text').textContent = status.running ? '运行中' : '已停止';
    $('#footer-uptime').textContent = '运行时间: ' + (status.uptime || '--');
  }

  function updateServicesList(services) {
    state.services = services;
    const svcKeys = ['storage', 'tss', 'ai'];
    const list = $('#services-list');
    list.innerHTML = svcKeys.map(key => {
      const s = services[key] || {};
      const running = s.running;
      const enabled = s.enabled;
      return `
        <div class="service-row">
          <div class="service-info">
            <div class="service-name">${s.name || key}</div>
            <div class="service-status ${running ? 'running' : ''}">${running ? '● 运行中' : '○ 未启用'}</div>
          </div>
          <button class="toggle ${enabled ? 'on' : ''} ${s.comingSoon ? 'disabled' : ''}"
            data-service="${key}" ${s.comingSoon ? 'disabled' : ''}
            title="${s.comingSoon ? '即将开放' : (enabled ? '点击关闭' : '点击开启')}">
          </button>
        </div>`;
    }).join('');

    // toggle 事件
    list.querySelectorAll('.toggle:not(.disabled)').forEach(btn => {
      btn.addEventListener('click', () => {
        const key = btn.dataset.service;
        btn.classList.toggle('on');
        const desc = list.querySelector(`[data-service="${key}"]`).closest('.service-row').querySelector('.service-status');
        const isOn = btn.classList.contains('on');
        desc.textContent = isOn ? '● 运行中' : '○ 未启用';
        desc.className = 'service-status' + (isOn ? ' running' : '');
      });
    });
  }

  // ── 重启 / 停止 ──
  function initActions() {
    $('#btn-restart').addEventListener('click', async () => {
      $('#btn-restart').textContent = '重启中...';
      $('#btn-restart').disabled = true;
      await callBackend('RestartNode');
      $('#btn-restart').textContent = '重启节点';
      $('#btn-restart').disabled = false;
      setTimeout(refreshDashboard, 1500);
    });

    $('#btn-stop').addEventListener('click', async () => {
      if (confirm('确定要停止节点吗？停止后设备将无法连接。')) {
        await callBackend('StopNode');
        refreshDashboard();
      }
    });
  }

  // ── 网络页面 ──
  async function refreshNetworkPage() {
    const pubKey = await callBackend('GetPublicKey');
    $('#pubkey-display').textContent = pubKey || '（公钥未生成）';
  }

  function initNetworkActions() {
    $('#btn-copy-pubkey').addEventListener('click', async () => {
      const key = $('#pubkey-display').textContent;
      if (key && key !== '加载中...') {
        await navigator.clipboard.writeText(key);
        const btn = $('#btn-copy-pubkey');
        btn.textContent = '已复制!';
        setTimeout(() => { btn.textContent = '复制'; }, 2000);
      }
    });
  }

  // ── 日志页面 ──
  function initLogFilters() {
    $$('.filter-btn').forEach(btn => {
      btn.addEventListener('click', () => {
        $$('.filter-btn').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        state.logFilter = btn.dataset.level;
        renderLogs();
      });
    });

    $('#btn-clear-logs').addEventListener('click', () => {
      state.logs = [];
      $('#log-container').innerHTML = '<p class="muted-text">暂无日志</p>';
    });
  }

  function addLog(level, message) {
    state.logs.push({ level, message, time: new Date().toLocaleTimeString() });
    if (state.currentPage === 'logs') renderLogs();
  }

  function renderLogs() {
    const filtered = state.logFilter === 'all'
      ? state.logs
      : state.logs.filter(l => l.level === state.logFilter);
    const container = $('#log-container');
    if (filtered.length === 0) {
      container.innerHTML = '<p class="muted-text">暂无日志</p>';
      return;
    }
    container.innerHTML = filtered.map(l =>
      `<div class="log-line ${l.level}"><span style="color:#484F58">${l.time}</span> ${l.message}</div>`
    ).join('');
    container.scrollTop = container.scrollHeight;
  }

  // ── 设置页面 ──
  async function refreshSettingsPage() {
    const settings = await callBackend('GetSettings');
    if (!settings) return;
    const list = $('#settings-list');
    list.innerHTML = `
      <div class="setting-row">
        <div>
          <div class="setting-label">服务端口</div>
          <div class="setting-desc">Node HTTP API 监听端口</div>
        </div>
        <input class="setting-input" id="input-port" type="number" value="${settings.port || 8100}">
      </div>
      <div class="setting-row">
        <div>
          <div class="setting-label">数据目录</div>
          <div class="setting-desc">${settings.dataDir || '--'}</div>
        </div>
      </div>
      <div class="setting-row">
        <div>
          <div class="setting-label">最小化到托盘</div>
          <div class="setting-desc">关闭窗口时最小化到托盘而非退出</div>
        </div>
        <button class="toggle ${settings.minimizeToTray ? 'on' : ''}" id="toggle-tray"></button>
      </div>
      <div class="setting-row">
        <div>
          <div class="setting-label">语言</div>
          <div class="setting-desc">中文</div>
        </div>
      </div>
    `;
    $('#toggle-tray').addEventListener('click', function () { this.classList.toggle('on'); });
  }

  function initSettingsActions() {
    $('#btn-save-settings').addEventListener('click', async () => {
      const port = parseInt($('#input-port').value) || 8100;
      const trayOn = $('#toggle-tray').classList.contains('on');
      await callBackend('SaveSettings', { port, minimizeToTray: trayOn });
      alert('设置已保存。端口修改后请重启节点生效。');
    });
  }

  // ── 启动 ──
  function init() {
    initNavigation();
    initActions();
    initNetworkActions();
    initLogFilters();
    initSettingsActions();

    // Wails 事件监听
    if (window.runtime && window.runtime.EventsOn) {
      window.runtime.EventsOn('status', (status) => {
        updateStatusCard(status);
        updateFooter(status);
      });
    }

    // 初始加载
    setTimeout(refreshDashboard, 1000);
  }

  // Wails 就绪回调
  window.onload = init;
})();
