/* ══════════════════════════════════════════════
   Sovexis Node v5.0
   ══════════════════════════════════════════════ */
(function() {
  'use strict';

  /* ───── bridge ───── */
  const cb = (m, ...a) => window.go?.main?.App?.[m]?.(...a) ?? Promise.resolve(null);
  const $  = s => document.querySelector(s);
  const $$ = s => document.querySelectorAll(s);

  /* ───── state ───── */
  var state = { page:'chat', dashboard:null, chatMsgs:[], dark:false, nodeInterval:null, stewardSk:null, sessions:[], activeSessionId:null, activeNodeId:'local' };

  // Streaming state
  var streamEl = null;           // Current streaming message DOM element
  var streamBuffer = '';         // Accumulated text before debounced DOM write
  var streamTimer = null;        // Debounce timer for DOM updates
  var streamDebounceMs = 50;     // 50ms debounce for batch DOM updates

  var LS_KEY_SESSIONS = 'sovexis-chat-sessions';
  var LS_KEY_DIVIDER = 'sovexis-chat-dividers';

  function saveDividerWidths() {
    var left = $('#chat-left');
    var data = {};
    if (left) data.left = left.offsetWidth;
    try { localStorage.setItem(LS_KEY_DIVIDER, JSON.stringify(data)); } catch(_) {}
  }

  function loadDividerWidths() {
    try {
      var raw = localStorage.getItem(LS_KEY_DIVIDER);
      if (!raw) return;
      var data = JSON.parse(raw);
      var left = $('#chat-left');
      if (left && data.left) left.style.width = Math.max(180, Math.min(400, data.left)) + 'px';
    } catch(_) {}
  }

  /* ═══════════════ HELPERS ═══════════════ */
  function esc(s) {
    return String(s||'').replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
  }
  function fmtUptime(sec) {
    if (!sec) return '--';
    var d = Math.floor(sec/86400), h = Math.floor((sec%86400)/3600), m = Math.floor((sec%3600)/60);
    return d>0 ? d+'d '+h+'h' : h>0 ? h+'h '+m+'m' : m+'m';
  }
  function fmtBytes(b) {
    if (!b || b<=0) return '0 B';
    var u = ['B','KB','MB','GB','TB'], i = 0, v = b;
    while (v >= 1024 && i < u.length-1) { v /= 1024; i++; }
    return v.toFixed(i>0?1:0) + ' ' + u[i];
  }

  /* ═══════════════ SIDEBAR ═══════════════ */
  function initSidebar() {
    $$('.sb-icon-btn').forEach(function(b) {
      b.addEventListener('click', function() {
        var page = this.dataset.page;
        if (page === 'settings') {
          if (window.Settings && Settings.openSettings) Settings.openSettings();
          return;
        }
        if (page === 'chat' && state.page === 'chat') {
          // toggle steward flyout
          var fly = $('#steward-flyout');
          if (fly) fly.classList.toggle('open');
          return;
        }
        switchPage(page);
      });
    });

    // steward flyout item click
    $$('.steward-fly-item').forEach(function(item) {
      item.addEventListener('click', function() {
        var sk = this.dataset.sk;
        state.stewardSk = sk;
        switchPage('chat');
        var fly = $('#steward-flyout');
        if (fly) fly.classList.remove('open');
      });
    });
  }

  var pageNames = { chat:'会话', tools:'技能', services:'服务', network:'网络', node:'节点' };
  var subMap = {
    chat: '让我们一起交流',
    tools: '选择你的伙伴技能',
    services: '在这里，想你所想，做你想做',
    network: '我们就在这里，互相寻觅',
    node: '节点的状态面板'
  };

  function switchPage(page) {
    if (state.page === page) return;
    state.page = page;
    $$('.sb-icon-btn').forEach(function(b) { b.classList.toggle('active', b.dataset.page === page); });
    var titleEl = $('#page-title');
    if (titleEl) titleEl.textContent = pageNames[page] || page;
    var subEl = $('#page-subtitle');
    if (subEl) subEl.textContent = subMap[page] || '';
    $$('.stack-page').forEach(function(p) { p.classList.toggle('active', p.dataset.page === page); });
    if (state.nodeInterval) { clearInterval(state.nodeInterval); state.nodeInterval = null; }
    if (page === 'chat') renderChat();
    else if (page === 'tools') renderToolsPage();
    else if (page === 'services') renderServicesPage();
    else if (page === 'network') renderNetworkPage();
    else if (page === 'node') renderNodePage();
  }

  /* ═══════════════ THEME ═══════════════ */
  function initThemeToggle() {
    var btn = $('#theme-btn'); if (!btn) return;
    var sun = btn.querySelector('.sun'), moon = btn.querySelector('.moon');
    function update() {
      sun.style.display = state.dark ? 'none' : '';
      moon.style.display = state.dark ? '' : 'none';
    }
    btn.addEventListener('click', function() {
      state.dark = !state.dark;
      applyTheme(state.dark);
      update();
    });
    cb('GetSettings').then(function(s) {
      if (s && s.colorScheme === 'dark') { state.dark = true; applyTheme(true); update(); }
    });
  }

  function applyTheme(dark) {
    var r = document.documentElement;
    if (dark) {
      r.style.setProperty('--bg', '#272C33');
      r.style.setProperty('--bg-panel', '#272C33');
      r.style.setProperty('--sb-bg', '#1F2329');
      r.style.setProperty('--sb-hover', '#2D3239');
      r.style.setProperty('--sb-active', '#1A2E22');
      r.style.setProperty('--text', '#E6EDF3');
      r.style.setProperty('--text-secondary', '#B4BAC4');
      r.style.setProperty('--text-hint', '#6B7280');
      r.style.setProperty('--border', '#3A3F48');
      r.style.setProperty('--divider', '#3A3F48');
    } else {
      r.style.setProperty('--bg', '#FFFFFF');
      r.style.setProperty('--bg-panel', '#F5F7FA');
      r.style.setProperty('--sb-bg', '#FFFFFF');
      r.style.setProperty('--sb-hover', '#F2F4F6');
      r.style.setProperty('--sb-active', '#E8F5EA');
      r.style.setProperty('--text', '#1E2124');
      r.style.setProperty('--text-secondary', '#5C626E');
      r.style.setProperty('--text-hint', '#9CA3AF');
      r.style.setProperty('--border', '#E5E7EB');
      r.style.setProperty('--divider', '#EBEEF2');
    }
    cb('SaveSettings', { colorScheme: dark ? 'dark' : 'light' });
  }

  /* ═══════════════ DROPDOWN ═══════════════ */
  function initDropdown() {
    var menu = $('#dropdown');
    if (!menu) return;
    var menuBtn = $('#menu-btn');
    if (menuBtn) {
      menuBtn.addEventListener('click', function(e) { e.stopPropagation(); menu.classList.toggle('show'); });
    }
    document.addEventListener('click', function(e) {
      if (menuBtn && !menu.contains(e.target) && e.target !== menuBtn) menu.classList.remove('show');
    });

    // auto-start toggle
    var autoStartEl = $('#dd-auto-start');
    if (autoStartEl) {
      autoStartEl.addEventListener('click', function() {
        this.classList.toggle('on');
        cb('SaveSettings', { autoStart: this.classList.contains('on') });
      });
    }

    // tray toggle
    var trayEl = $('#dd-tray');
    if (trayEl) {
      trayEl.addEventListener('click', function() {
        this.classList.toggle('on');
        cb('SaveSettings', { minimizeToTray: this.classList.contains('on') });
      });
    }

    // help & about — opens standalone About modal
    var aboutEl = $('#dd-about');
    if (aboutEl) {
      aboutEl.addEventListener('click', function() {
        menu.classList.remove('show');
        openAboutModal();
      });
    }

    // load initial state
    cb('GetSettings').then(function(s) {
      if (!s) return;
      if (s.autoStart && $('#dd-auto-start')) $('#dd-auto-start').classList.add('on');
      if (s.minimizeToTray && $('#dd-tray')) $('#dd-tray').classList.add('on');
    });
  }

  /* ═══════════════ CHAT ═══════════════ */
  function addChatMsg(role, text) {
    state.chatMsgs.push({ role: role, text: text });
    var c = $('#chat-msgs'); if (!c) return null;
    var d = document.createElement('div');
    d.className = 'chat-msg ' + role;
    d.textContent = text;
    c.appendChild(d);
    c.scrollTop = c.scrollHeight;
    return d;
  }

  // appendTextToMsg appends text to the last message DOM element
  function appendTextToMsg(el, text) {
    if (!el) return;
    el.textContent = (el.textContent || '') + text;
    // Update the corresponding state entry
    var last = state.chatMsgs[state.chatMsgs.length - 1];
    if (last) last.text = el.textContent;
    var c = $('#chat-msgs');
    if (c) c.scrollTop = c.scrollHeight;
  }

  // renderConfirmCard renders a confirmation card in the chat for tool authorization
  function renderConfirmCard(toolName, reason) {
    var c = $('#chat-msgs'); if (!c) return;
    var card = document.createElement('div');
    card.className = 'chat-msg confirm-card';
    var safeName = esc(toolName || '未知工具');
    var safeReason = esc(reason || '管家请求执行操作');
    card.innerHTML = '<div class="confirm-card-body">' +
      '<div class="confirm-card-icon">&#x26A0;</div>' +
      '<div class="confirm-card-title">工具执行确认</div>' +
      '<div class="confirm-card-tool">工具: <strong>' + safeName + '</strong></div>' +
      '<div class="confirm-card-reason">原因: ' + safeReason + '</div>' +
      '<div class="confirm-card-actions">' +
      '<button class="btn btn-primary btn-confirm-approve" data-tool="' + safeName + '">确认授权</button>' +
      '<button class="btn btn-small btn-confirm-deny" data-tool="' + safeName + '">拒绝</button>' +
      '</div></div>';
    c.appendChild(card);
    c.scrollTop = c.scrollHeight;

    // Bind approve button
    var approveBtn = card.querySelector('.btn-confirm-approve');
    if (approveBtn) approveBtn.addEventListener('click', function() {
      cb('IssueC08Token', toolName);
      card.querySelector('.confirm-card-body').innerHTML =
        '<div class="confirm-card-result">已授权执行 &quot;' + safeName + '&quot;</div>';
    });

    // Bind deny button
    var denyBtn = card.querySelector('.btn-confirm-deny');
    if (denyBtn) denyBtn.addEventListener('click', function() {
      cb('CancelC08Token', toolName);
      card.querySelector('.confirm-card-body').innerHTML =
        '<div class="confirm-card-result denied">已拒绝 &quot;' + safeName + '&quot;</div>';
    });
  }

  function esc(s) {
    if (!s) return '';
    return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
  }

  /* ── Session List · localStorage based ── */
  function loadSessionsFromStorage() {
    try {
      var raw = localStorage.getItem(LS_KEY_SESSIONS);
      return raw ? JSON.parse(raw) : {};
    } catch(_) { return {}; }
  }
  function saveSessionsToStorage(data) {
    try { localStorage.setItem(LS_KEY_SESSIONS, JSON.stringify(data)); } catch(_) {}
  }

  function buildSessionList() {
    var stored = loadSessionsFromStorage();
    var sorted = state.sessions.slice().sort(function(a, b) {
      if (a.pinned && !b.pinned) return -1;
      if (!a.pinned && b.pinned) return 1;
      if (a.pinned && b.pinned && a.isLocal) return -1;
      if (a.pinned && b.pinned && b.isLocal) return 1;
      return (b.lastActive || 0) - (a.lastActive || 0);
    });
    return sorted.map(function(s) {
      var letter = (s.stewardName || s.topic || 'S')[0].toUpperCase();
      var topic = esc(s.topic || '未命名');
      var stype = s.isLocal ? '伙伴' : '远程节点';
      var online = s.online;
      var active = s.id === state.activeSessionId ? ' active' : '';
      // last message preview
      var sdata = stored[s.id];
      var lastMsg = '';
      if (sdata && sdata.messages && sdata.messages.length) {
        var last = sdata.messages[sdata.messages.length - 1];
        lastMsg = esc((last.text || '').replace(/\n/g, ' '));
        if (lastMsg.length > 24) lastMsg = lastMsg.substring(0, 24) + '…';
      }
      var h = '<div class="chat-session-card' + active + '" data-sid="' + esc(s.id) + '" onclick="window._selectSession(\'' + esc(s.id) + '\')">';
      // avatar click → open identity card (local or peer)
      h += '<div class="session-avatar' + (online ? ' online' : '') + '" onclick="event.stopPropagation();window._openPeerIdentity(\'' + esc(s.id) + '\')"><span>' + letter + '</span></div>';
      // body: 3 rows
      h += '<div class="session-body">';
      h += '<div class="session-row1">';
      h += '<span class="session-name">' + topic + (s.pinned ? ' <span class="pin-icon-inline" style="font-size:12px;color:var(--grn);vertical-align:middle">&#x1F4CC;</span>' : '') + '</span>';
      h += '</div>';
      h += '<div class="session-row2">' + stype + '</div>';
      if (lastMsg) {
        h += '<div class="session-row3">' + lastMsg + '</div>';
      }
      h += '</div>';
      // menu button
      h += '<button class="session-menu-btn" data-sid="' + esc(s.id) + '" title="更多" onclick="event.stopPropagation();window._showSessionMenu(\'' + esc(s.id) + '\',event)">&#x22EF;</button>';
      h += '</div>';
      return h;
    }).join('');
  }
  window._showSessionMenu = showSessionMenu;

  function renderSessionList() {
    var list = $('#chat-session-list');
    if (!list) return;
    list.innerHTML = buildSessionList();
  }

  async function initSessionList() {
    // Load from localStorage chat history
    var stored = loadSessionsFromStorage();
    state.sessions = [];

    // Local steward is always present (memory can't be deleted)
    var localData = stored['local'] || { topic: '本地管家', pinned: true, lastActive: 0, stewardName: 'Sovexis管家', nodeName: '本地管家' };
    state.sessions.push({
      id: 'local',
      nodeName: localData.nodeName || '本地管家',
      stewardName: localData.stewardName || 'Sovexis管家',
      topic: localData.topic || '本地管家',
      isLocal: true,
      pinned: localData.pinned !== false,
      online: false,
      modelLoaded: false,
      modelName: '',
      lastActive: localData.lastActive || 0
    });

    // Non-local sessions from storage (P2P/mDNS peers with chat history)
    Object.keys(stored).forEach(function(k) {
      if (k === 'local') return;
      var d = stored[k];
      if (!d || !d.messages || d.messages.length === 0) return; // only show sessions with history
      state.sessions.push({
        id: k,
        nodeName: d.nodeName || k,
        stewardName: d.stewardName || '远程管家',
        topic: d.topic || k,
        isLocal: false,
        pinned: d.pinned || false,
        online: false,
        modelLoaded: false,
        modelName: '',
        lastActive: d.lastActive || 0
      });
    });

    if (!state.activeSessionId || !state.sessions.find(function(s) { return s.id === state.activeSessionId; })) {
      state.activeSessionId = 'local';
    }
    renderSessionList();
  }

  function loadSessionMessages(sessionId) {
    var stored = loadSessionsFromStorage();
    var s = stored[sessionId];
    return (s && s.messages) ? s.messages.slice() : [];
  }

  function saveSessionMessages(sessionId, msgs) {
    var stored = loadSessionsFromStorage();
    if (!stored[sessionId]) {
      var sess = state.sessions.find(function(s) { return s.id === sessionId; });
      stored[sessionId] = {
        topic: sess ? sess.topic : sessionId,
        pinned: sess ? sess.pinned : false,
        lastActive: Date.now(),
        stewardName: sess ? sess.stewardName : '',
        nodeName: sess ? sess.nodeName : '',
        messages: []
      };
    }
    stored[sessionId].messages = msgs;
    stored[sessionId].lastActive = Date.now();
    // Update topic from session state
    var sess = state.sessions.find(function(s) { return s.id === sessionId; });
    if (sess) {
      stored[sessionId].topic = sess.topic;
      stored[sessionId].pinned = sess.pinned;
    }
    saveSessionsToStorage(stored);
  }

  function selectSession(id) {
    state.activeSessionId = id;
    $$('.chat-session-card').forEach(function(card) {
      card.classList.toggle('active', card.dataset.sid === id);
    });
    var sess = state.sessions.find(function(s) { return s.id === id; });
    if (sess) {
      var topicName = $('#chat-topic-name');
      if (topicName) {
        topicName.textContent = sess.topic;
        if (sess.pinned) {
          var pinSpan = document.createElement('span');
          pinSpan.style.cssText = 'font-size:12px;color:var(--grn);margin-left:4px;vertical-align:middle';
          pinSpan.textContent = '\uD83D\uDCCC';
          topicName.appendChild(pinSpan);
        }
      }
      var topicSub = $('#chat-topic-sub');
      if (topicSub) topicSub.textContent = sess.stewardName + ' · ' + sess.nodeName;
      var topicLetter = $('#chat-topic-letter');
      if (topicLetter) topicLetter.textContent = (sess.stewardName || 'S')[0].toUpperCase();
    }
    // Load messages from localStorage for this session
    state.chatMsgs = loadSessionMessages(id);
    var msgsEl = $('#chat-msgs');
    if (msgsEl) {
      msgsEl.innerHTML = '';
      state.chatMsgs.forEach(function(m) {
        var d = document.createElement('div');
        d.className = 'chat-msg ' + m.role;
        d.textContent = m.text;
        msgsEl.appendChild(d);
      });
      if (msgsEl.scrollHeight > 0) msgsEl.scrollTop = msgsEl.scrollHeight;
    }
    updatePills();
    updateSendButton();
    // Update lastActive
    if (sess) sess.lastActive = Date.now();
    if (id === 'local' && state.chatMsgs.length === 0) {
      proactiveGreet();
    }
  }

  function togglePin(id) {
    var sess = state.sessions.find(function(s) { return s.id === id; });
    if (!sess) return;
    sess.pinned = !sess.pinned;
    // Persist pin status
    var stored = loadSessionsFromStorage();
    if (stored[id]) stored[id].pinned = sess.pinned;
    else stored[id] = { topic: sess.topic, pinned: sess.pinned, lastActive: sess.lastActive || 0, stewardName: sess.stewardName, nodeName: sess.nodeName, messages: [] };
    saveSessionsToStorage(stored);
    renderSessionList();
  }

  function showSessionMenu(id, e) {
    if (e) e.stopPropagation();
    var existing = $('#session-context-menu');
    if (existing) existing.remove();
    var isLocal = id === 'local';
    var sess = state.sessions.find(function(s) { return s.id === id; });
    var pinned = sess && sess.pinned;
    var x = (e && e.clientX) || 100;
    var y = (e && e.clientY) || 100;
    var menu = document.createElement('div');
    menu.id = 'session-context-menu';
    menu.style.cssText = 'position:fixed;left:' + x + 'px;top:' + y + 'px;background:var(--bg);border:1px solid var(--border);border-radius:8px;box-shadow:0 4px 16px rgba(0,0,0,0.12);z-index:1000;min-width:120px;padding:4px 0;font-size:13px';
    menu.innerHTML = '<div style="padding:8px 16px;cursor:pointer;color:var(--text)" id="ctx-pin">' + (pinned ? '取消置顶' : '置顶会话') + '</div>'
      + '<div style="padding:8px 16px;cursor:pointer;color:var(--text)" id="ctx-export">导出</div>'
      + (isLocal ? '' : '<div style="padding:8px 16px;cursor:pointer;color:var(--danger)" id="ctx-delete">删除</div>');
    document.body.appendChild(menu);
    var pinEl = $('#ctx-pin');
    if (pinEl) pinEl.addEventListener('click', function() {
      menu.remove();
      togglePin(id);
    });
    var exportEl = $('#ctx-export');
    if (exportEl) exportEl.addEventListener('click', function() {
      menu.remove();
      exportSession(id);
    });
    var deleteEl = $('#ctx-delete');
    if (deleteEl) deleteEl.addEventListener('click', function() {
      menu.remove();
      if (!isLocal) deleteSession(id);
    });
    setTimeout(function() {
      function closeMenu(ev) {
        if (!menu.contains(ev.target)) { menu.remove(); document.removeEventListener('click', closeMenu); }
      }
      document.addEventListener('click', closeMenu);
    }, 0);
  }

  function exportSession(id) {
    var sess = state.sessions.find(function(s) { return s.id === id; });
    var msgs = (id === state.activeSessionId) ? state.chatMsgs : loadSessionMessages(id);
    var lines = ['# 会话: ' + (sess ? sess.topic : id)];
    lines.push('## ' + (sess ? sess.stewardName + ' · ' + sess.nodeName : ''));
    lines.push('');
    msgs.forEach(function(m) {
      lines.push((m.role === 'user' ? '用户' : '管家') + ': ' + m.text);
    });
    var blob = new Blob([lines.join('\n')], {type:'text/plain;charset=utf-8'});
    var a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = (sess ? sess.topic : '会话') + '.txt';
    a.click();
    URL.revokeObjectURL(a.href);
  }

  function deleteSession(id) {
    if (id === 'local') return;
    var stored = loadSessionsFromStorage();
    delete stored[id];
    saveSessionsToStorage(stored);
    state.sessions = state.sessions.filter(function(s) { return s.id !== id; });
    if (state.activeSessionId === id) selectSession('local');
    renderSessionList();
  }

  window._selectSession = selectSession;

  function updateSendButton() {
    var btn = $('#btn-send');
    if (!btn) return;
    var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
    if (sess && !sess.isLocal) {
      btn.disabled = false;
      btn.removeAttribute('disabled');
    } else if (sess && sess.modelLoaded) {
      btn.disabled = false;
      btn.removeAttribute('disabled');
    } else {
      btn.disabled = true;
      btn.setAttribute('disabled', '');
    }
  }

  function updatePills() {
    var pills = $('#chat-pills');
    if (!pills) return;
    var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
    pills.style.display = (sess && sess.isLocal) ? '' : 'none';
  }

  function initAttach() {
    var attachBtn = $('#btn-attach');
    if (!attachBtn) return;
    attachBtn.addEventListener('click', function() {
      cb('OpenFileDialog', '选择文件', '*').then(function(path) {
        if (path) {
          sendMsg(path);
        }
      });
    });
  }

  /* ── Chat Main ── */
  async function sendMsg(filePath) {
    var input = $('#chat-input'); if (!input) return;
    var text = (input.value || '').trim();
    if (!text && !filePath) return;
    input.value = ''; input.style.height = 'auto';
    if (filePath) {
      text = (text ? text + '\n' : '') + '[文件: ' + filePath + ']';
    }
    if (!text) return;
    addChatMsg('user', text);
    // Save to localStorage
    saveSessionMessages(state.activeSessionId, state.chatMsgs);
    var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
    if (sess && sess.isLocal) {
      // Stream mode: create placeholder and call StewardChatStream
      streamEl = addChatMsg('assistant', '');
      streamBuffer = '';
      cb('StewardChatStream', text);
      // Stream tokens arrive via EventsOn('steward-token') in init()
    } else if (sess) {
      var reply = await cb('SendP2PMessage', sess.id, text);
      addChatMsg('assistant', reply || '（未收到回复）');
    } else {
      var reply2 = await cb('StewardChat', text);
      addChatMsg('assistant', reply2 || '（未收到回复）');
    }
    // Save reply to localStorage
    saveSessionMessages(state.activeSessionId, state.chatMsgs);
    updateSendButton();
  }

  async function proactiveGreet() {
    if (state.activeSessionId !== 'local') return;

    // Check if this is a first visit — show quick-start guide messages
    if (!localStorage.getItem('sovexis-onboarded')) {
      localStorage.setItem('sovexis-onboarded', 'true');
      addChatMsg('assistant', '欢迎！我是你的 Sovexis 加密管家。以下是几个快速上手指令：');
      addChatMsg('assistant', '🗨️ **搜索与问答**\n直接告诉我你想找什么，我会搜索你的笔记和记忆。例如：「帮我找上周关于合同的记录」');
      addChatMsg('assistant', '🔐 **管理身份与凭证**\n我可以帮你管理 DID 身份、凭证和授权。例如：「我的身份」或「看看我的凭证」');
      addChatMsg('assistant', '📊 **节点与网络**\n随时查看你的节点状态、连接情况和网络健康。例如：「状态」或「检查网络」');
      scrollToBottom();
      return; // onboarding messages are enough; skip LLM greet on first visit
    }

    try {
      var d = state.dashboard || await cb('GetDashboardData');
      if (d) state.dashboard = d;
      var st = (d && d.status) || {}, cr = (d && d.credit) || {}, us = (d && d.storageUsage) || {};
      var ctx = '你是Sovexis智能管家。节点:' + ((st.running===true)?'在线':'离线')
        + ', LV' + (cr.level||1)
        + ', 存储' + (us.claimed>0 ? Math.round(us.claimed/10737418240*100) : 0) + '%'
        + ', ' + (st.deviceCount||0) + '台设备。请主动问候。';
      var reply = await cb('StewardChat', ctx);
      if (reply) { addChatMsg('assistant', reply); return; }
    } catch(_) {}
    addChatMsg('assistant', '你好！我是Sovexis智能管家。');
  }

  function initChat() {
    loadDividerWidths();
    // Agent drawer toggle
    var toggleBtn = $('#chat-agent-toggle');
    var drawer = $('#chat-agent-drawer');
    if (toggleBtn && drawer) {
      toggleBtn.addEventListener('click', function() {
        var open = !drawer.classList.contains('open');
        drawer.classList.toggle('open');
        if (!open) drawer.style.width = '';
      });
    }

     var sendBtn = $('#btn-send');
    if (sendBtn) sendBtn.addEventListener('click', sendMsg);
    var input = $('#chat-input');
    if (input) {
      input.addEventListener('keydown', function(e) {
        if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); sendMsg(); }
      });
    }
    $$('.pill').forEach(function(p) {
      p.addEventListener('click', function() {
        if (input) { input.value = this.dataset.qa; }
        sendMsg();
      });
    });
    initAttach();

    // topic name editable
    var topicName = $('#chat-topic-name');
    if (topicName) {
      topicName.addEventListener('blur', function() {
        var newTopic = (topicName.textContent || '').trim();
        if (!newTopic) return;
        var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
        if (sess) {
          sess.topic = newTopic;
          cb('SaveSettings', { sessions: state.sessions.map(function(s) {
            return { id: s.id, topic: s.topic, pinned: s.pinned };
          })});
          renderSessionList();
        }
      });
    }

    // account selector
    var selAccount = $('#sel-account');
    if (selAccount) {
      if (selAccount.options && selAccount.options.length === 0) {
        selAccount.innerHTML = '<option value="default">默认账户</option>';
      }
      selAccount.addEventListener('change', function() {
        initSessionList().then(function() {
          selectSession('local');
        });
      });
    }

    // divider drag (left only; right uses tab button)
    var dividerL = $('#chat-divider-l');
    var dragState = { dragging: false, startX: 0, startW: 0 };
    function startDrag(e) {
      dragState.dragging = true;
      dragState.startX = e.clientX;
      var target = dividerL && dividerL.previousElementSibling;
      dragState.startW = target ? target.offsetWidth : 280;
      e.preventDefault();
    }
    function onMouseMove(e) {
      if (!dragState.dragging) return;
      var delta = e.clientX - dragState.startX;
      var newW = Math.max(180, Math.min(400, dragState.startW + delta));
      var target = dividerL && dividerL.previousElementSibling;
      if (target) target.style.width = newW + 'px';
    }
    function onMouseUp() {
      if (dragState.dragging) saveDividerWidths();
      dragState.dragging = false;
    }
    if (dividerL) dividerL.addEventListener('mousedown', startDrag);
    document.addEventListener('mousemove', onMouseMove);
    document.addEventListener('mouseup', onMouseUp);
  }

  async function refreshModelList() {
    var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
    if (!sess || !sess.isLocal) {
      updateSendButton();
      updatePills();
      return;
    }
    var info = await cb('GetModelInfo') || {};
    if (info && info.name) {
      sess.modelLoaded = true;
      sess.modelName = info.name;
    } else {
      sess.modelLoaded = false;
      sess.modelName = '';
    }
    updateSendButton();
    updatePills();
  }

  function renderStewardConfig() {
    var c = $('#steward-config'); if (!c) return;
    if (!state.stewardSk) { c.innerHTML = ''; return; }
    var sk = state.stewardSk;
    var h = '';
    if (window.Settings && Settings.renderPersonality) {
      h += Settings.renderPersonality(sk);
    } else {
      h += '<div class="card"><div class="card-title">个性设置</div><div class="card-sub">' + esc(sk.name || '管家') + '</div></div>';
    }
    if (window.Settings && Settings.renderToolsStg) {
      h += Settings.renderToolsStg(sk);
    } else {
      h += '<div class="card"><div class="card-title">工具</div><div class="card-sub">---</div></div>';
    }
    if (window.Settings && Settings.renderLearning) {
      h += Settings.renderLearning(sk);
    } else {
      h += '<div class="card"><div class="card-title">学习</div><div class="card-sub">---</div></div>';
    }
    if (window.Settings && Settings.renderStewardAbout) {
      h += Settings.renderStewardAbout(sk);
    } else {
      h += '<div class="card"><div class="card-title">关于</div><div class="card-sub">' + esc(sk.desc || '') + '</div></div>';
    }
    c.innerHTML = h;
  }

  function renderChat() {
    if (state.sessions.length === 0) {
      initSessionList().then(function() {
        selectSession('local');
      });
    } else {
      selectSession('local');
    }
    renderStewardConfig();
  }

  /* ═══════════════ TOOLS ═══════════════ */
  async function renderToolsPage() {
    var builtins = [
      { n:'网络状态查询', d:'查询P2P网络连接状态和信任评分', m:'query_network_status' },
      { n:'信用评分管理', d:'查询和管理节点的信用等级',           m:'query_credit_score' },
      { n:'设备绑定管理', d:'管理设备间的安全绑定关系',           m:'manage_binding' },
      { n:'每日摘要生成', d:'自动生成节点运行日报',               m:'generate_daily_summary' },
      { n:'外部信息搜索', d:'联网搜索外部信息和知识',             m:'search_external_info' },
      { n:'P2P消息发送',  d:'向其他节点发送P2P消息',             m:'send_p2p_message' }
    ];
    var h = '<div class="card"><div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px">';
    h += '<div class="card-title" style="font-size:13px;margin-bottom:0">内置工具</div>';
    h += '<div style="display:flex;gap:6px">';
    h += '<button class="btn btn-small btn-primary" id="btn-skill-url" style="font-size:11px">+ URL 添加</button>';
    h += '<button class="btn btn-small" id="btn-skill-file" style="font-size:11px">+ 文件选择</button>';
    h += '</div></div>';
    h += '<div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:8px">';
    builtins.forEach(function(t, idx) {
      h += '<div class="card skill-card">';
      h += '<div class="card-title" style="font-size:12px">' + esc(t.n) + '</div>';
      h += '<div class="card-sub" style="font-size:11px">' + esc(t.d) + '</div>';
      h += '<div style="margin-top:6px"><span class="badge badge-green" style="font-size:10px">内置</span></div>';
      h += '</div>';
    });
    h += '</div></div>';

    var content = $('#tools-content');
    if (content) content.innerHTML = h;

    // URL 添加
    var urlBtn = $('#btn-skill-url');
    if (urlBtn) urlBtn.addEventListener('click', function() {
      var url = prompt('输入 MCP 技能包 URL 或本地路径：');
      if (url && url.trim()) {
        cb('InstallSkillByURL', url.trim()).then(function(r) {
          if (r && r.ok !== false) { alert('技能已添加：' + (r.name || url)); }
          else { alert('添加失败：' + ((r && r.error) || '未知错误')); }
        }).catch(function() { alert('添加失败'); });
      }
    });

    // 文件选择添加
    var fileBtn = $('#btn-skill-file');
    if (fileBtn) fileBtn.addEventListener('click', async function() {
      var file = await cb('OpenFileDialog', '选择 MCP 技能配置', '*.json;*.yaml');
      if (file) {
        cb('InstallSkillByFile', file).then(function(r) {
          if (r && r.ok !== false) { alert('技能已添加：' + (r.name || file)); }
          else { alert('添加失败：' + ((r && r.error) || '未知错误')); }
        }).catch(function() { alert('添加失败'); });
      }
    });
  }

  /* ═══════════════ SERVICES ═══════════════ */
  async function renderServicesPage() {
    var contracts = await cb('GetContracts') || [];
    var paymentsRaw = await cb('GetPaymentHistory', '') || [];
    var payments = Array.isArray(paymentsRaw) ? paymentsRaw : [];
    var d = state.dashboard || await cb('GetDashboardData');
    if (d) state.dashboard = d;
    var staking = (d && d.staking) || {};
    var usage = (d && d.storageUsage) || {};
    var creds = (d && d.credentials) || [];
    var claimed = usage.claimed || 0;
    var pct = claimed > 0 ? Math.min(Math.round(claimed / 10737418240 * 100), 100) : 0;
    var activeContracts = contracts.filter(function(c) { return c.status === 'ACTIVE'; });

    var h = '';

    // ── Panel 1: 信用凭证 ──
    h += '<div class="collapse-panel" id="panel-service-creds">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-service-creds\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">信用凭证</div>';
    h += '<div class="collapse-header-right">' + (creds.length || 0) + ' 个已签发<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (creds.length) {
      creds.forEach(function(c) {
        var statusColor = c.status === 'valid' ? 'var(--grn)' : (c.status === 'expired' ? 'var(--danger)' : 'var(--warning)');
        var statusBg = c.status === 'valid' ? 'var(--grn-light)' : (c.status === 'expired' ? '#FDE8E8' : '#FEF7E0');
        var statusLabel = c.status === 'valid' ? '有效' : (c.status === 'expired' ? '已过期' : '待验证');
        h += '<div style="display:flex;align-items:center;padding:8px 10px;margin-bottom:8px;background:var(--bg-panel);border-radius:8px">';
        h += '<div style="flex:1"><div style="font-size:13px;font-weight:600">' + esc(c.type || '身份凭证') + '</div>';
        h += '<div style="font-size:11px;color:var(--text-hint)">签发方: ' + esc((c.issuerDid || '').substring(0, 16)) + '</div>';
        h += '<div style="font-size:10px;color:var(--text-hint)">' + esc(c.issueDate || '--') + '</div></div>';
        h += '<span style="padding:2px 8px;border-radius:3px;font-size:10px;font-weight:600;background:' + statusBg + ';color:' + statusColor + '">' + statusLabel + '</span>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">暂无信用凭证</div>';
    }
    h += '</div>';
    h += '</div>';

    // ── Panel 2: 存储合约 ──
    h += '<div class="collapse-panel" id="panel-service-storage">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-service-storage\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">存储合约</div>';
    h += '<div class="collapse-header-right">' + activeContracts.length + ' 个活跃<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body">';
    h += '<div style="padding:12px">';
    // 存储进度条
    var storageColor = pct > 80 ? 'var(--danger)' : (pct > 50 ? 'var(--warning)' : 'var(--grn)');
    h += '<div style="margin-bottom:12px"><div style="display:flex;justify-content:space-between;font-size:12px;margin-bottom:4px"><span>存储使用</span><span style="color:var(--text-hint)">' + fmtBytes(claimed) + ' / 10 GB</span></div>';
    h += '<div style="flex:1;height:6px;background:var(--border);border-radius:3px"><div style="width:' + pct + '%;height:100%;background:' + storageColor + ';border-radius:3px;transition:width .3s"></div></div></div>';
    // 合约列表
    if (contracts.length) {
      contracts.forEach(function(c) {
        var statColor = c.status === 'ACTIVE' ? 'var(--grn)' : (c.status === 'DISPUTED' ? 'var(--danger)' : 'var(--warning)');
        var statBg = c.status === 'ACTIVE' ? 'var(--grn-light)' : (c.status === 'DISPUTED' ? '#FDE8E8' : '#FEF7E0');
        h += '<div style="display:flex;align-items:center;padding:8px 10px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px;font-size:12px">';
        h += '<div style="flex:1;min-width:0">';
        h += '<div><span style="font-family:monospace;font-size:10px">#' + esc((c.id || c.contractId || '').substring(0, 12)) + '</span><span style="margin-left:6px;font-weight:600">' + esc((c.consumerDid || '').substring(0, 14)) + '</span></div>';
        h += '<div style="color:var(--text-hint);font-size:10px">' + fmtBytes(c.size || 0) + ' · ' + (c.duration || 0) + '天 · ' + (c.price || 0) + ' AGT</div></div>';
        h += '<span style="margin-right:8px;padding:2px 8px;border-radius:3px;font-size:10px;font-weight:600;background:' + statBg + ';color:' + statColor + '">' + esc(c.status || '--') + '</span>';
        if (c.status === 'ACTIVE') { h += '<button class="btn btn-small" style="padding:3px 8px;font-size:10px" onclick="window._postProof(\'' + esc(c.id||c.contractId) + '\')">提交PoSt</button>'; }
        if (c.status === 'DISPUTED') { h += '<button class="btn btn-small btn-danger" style="padding:3px 8px;font-size:10px" onclick="window._raiseDispute(\'' + esc(c.id||c.contractId) + '\')">发起争议</button>'; }
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);padding:8px 0;text-align:center">暂无存储合约</div>';
    }
    h += '</div>';
    h += '</div>';
    h += '</div>';

    // ── Panel 3: 支付历史 ──
    h += '<div class="collapse-panel" id="panel-service-payments">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-service-payments\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">支付历史</div>';
    h += '<div class="collapse-header-right">共 ' + payments.length + ' 条<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    h += '<div style="margin-bottom:10px;display:flex;gap:6px">';
    h += '<button class="payment-filter active btn btn-small" data-filter="all" style="font-size:11px;padding:3px 10px">全部</button>';
    h += '<button class="payment-filter btn btn-small" data-filter="in" style="font-size:11px;padding:3px 10px">转入</button>';
    h += '<button class="payment-filter btn btn-small" data-filter="out" style="font-size:11px;padding:3px 10px">转出</button>';
    h += '</div>';
    h += '<div id="payment-list">';
    if (payments.length) {
      payments.slice(0, 20).forEach(function(p) {
        var isIn = (p.direction === 'in' || p.type === 'in' || (p.amount||0) > 0);
        var dirIcon = isIn ? '<span style="color:var(--grn);font-size:16px">↑</span>' : '<span style="color:var(--danger);font-size:16px">↓</span>';
        var dirLabel = isIn ? '转入' : '转出';
        h += '<div class="payment-row" data-type="' + (isIn ? 'in' : 'out') + '" style="display:flex;align-items:center;padding:6px 0;border-bottom:1px solid var(--divider);font-size:12px;gap:8px">';
        h += '<span style="width:20px;text-align:center">' + dirIcon + '</span>';
        h += '<span style="flex:1;font-weight:600;color:' + (isIn ? 'var(--grn)' : 'var(--danger)') + '">' + (isIn ? '+' : '') + (p.amount || 0) + ' AGT</span>';
        h += '<span style="color:var(--text-hint);font-size:10px;font-family:monospace">' + esc((p.counterpartyDid || p.fromDid || p.toDid || '').substring(0, 12)) + '</span>';
        h += '<span style="color:var(--text-hint);font-size:11px">' + esc(p.time || p.timestamp || '') + '</span>';
        h += '<span style="font-size:10px;padding:2px 6px;border-radius:3px;background:' + (p.status === 'confirmed' ? 'var(--grn-light)' : '#FEF7E0') + ';color:' + (p.status === 'confirmed' ? 'var(--grn)' : 'var(--warning)') + '">' + esc(p.status || dirLabel) + '</span>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">暂无支付记录</div>';
    }
    h += '</div>';
    h += '</div>';
    h += '</div>';

    // ── Panel 4: 质押管理 ──
    h += '<div class="collapse-panel" id="panel-service-staking">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-service-staking\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">质押管理</div>';
    h += '<div class="collapse-header-right">锁定 ' + (staking.locked || 0) + ' / 可用 ' + (staking.available || 0) + ' AGT<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    h += '<div style="display:grid;grid-template-columns:repeat(3,1fr);gap:12px">';
    h += '<div class="stat-card" style="text-align:center;padding:16px"><div style="font-size:28px;color:var(--warning);margin-bottom:4px">🔒</div><div style="font-size:20px;font-weight:700">' + (staking.locked || 0) + '</div><div class="card-sub">锁定中 AGT</div></div>';
    h += '<div class="stat-card" style="text-align:center;padding:16px"><div style="font-size:28px;color:var(--grn);margin-bottom:4px">🔓</div><div style="font-size:20px;font-weight:700">' + (staking.available || 0) + '</div><div class="card-sub">可用 AGT</div></div>';
    h += '<div class="stat-card" style="text-align:center;padding:16px"><div style="font-size:28px;color:var(--text);margin-bottom:4px">📊</div><div style="font-size:20px;font-weight:700">' + (staking.total || 0) + '</div><div class="card-sub">总质押 AGT</div></div>';
    h += '</div>';
    h += '<button class="btn btn-primary" style="margin-top:12px;width:100%" onclick="(function(){var a=parseFloat(prompt(\'请输入调整金额（正数增加，负数释放）:\',\'0\')||0);if(a!==0){cb(\'AdjustStake\',a).then(function(r){alert(r);renderServicesPage();}).catch(function(e){alert(\'操作失败: \'+e)});}})()">调整质押</button>';
    h += '</div>';
    h += '</div>';

    var content = $('#services-content');
    if (content) content.innerHTML = h;

    // ── event bindings ──
    $$('.payment-filter').forEach(function(btn) {
      btn.addEventListener('click', function() {
        $$('.payment-filter').forEach(function(b) { b.classList.remove('active'); });
        this.classList.add('active');
        var filter = this.dataset.filter;
        $$('.payment-row').forEach(function(row) {
          row.style.display = (filter === 'all' || row.dataset.type === filter) ? '' : 'none';
        });
      });
    });
    window._postProof = function(id) {
      cb('GenerateProof', id).then(function(r) {
        var msg = typeof r === 'string' ? r : JSON.stringify(r);
        alert(msg.indexOf('ok:') === 0 ? 'PoSt 证明已生成并发送' : '证明生成失败:\n' + msg.replace('ok:',''));
        renderServicesPage();
      }).catch(function(e) { alert('证明生成异常: ' + e); });
    };
    window._raiseDispute = function(id) {
      var reason = prompt('请输入争议原因:');
      if (reason === null) return;
      if (!reason.trim()) { alert('争议原因不能为空'); return; }
      cb('ResolveContractDispute', id, reason.trim()).then(function(r) {
        alert(r === 'ok' ? '争议已提交' : r);
        renderServicesPage();
      }).catch(function(e) { alert('提交失败: ' + e); });
    };
  }

  /* ═══════════════ NETWORK ═══════════════ */
  async function renderNetworkPage() {
    var peers = await cb('GetP2PPeers') || [];
    var mdns = await cb('GetMDNSPeers') || [];
    var lb = await cb('GetTrustLeaderboard') || [];
    var binding = await cb('GetConnectedDevices') || [];
    var now = Date.now();

    // sort peers: online first
    var sorted = peers.slice().sort(function(a,b) { return (b.connected||b.isOnline?1:0)-(a.connected||a.isOnline?1:0); });
    var onlinePeers = sorted.filter(function(p) { return p.connected || p.isOnline; });
    // count mobile devices
    var mobileDevs = binding.filter(function(d) { return d.status !== 'pending'; });
    var onlineMobiles = mobileDevs.filter(function(d) { return d.isOnline !== false; });
    var topLv = lb.length > 0 ? Math.max.apply(null, lb.map(function(e) { return e.creditLevel || e.level || 1; })) : 1;

    var h = '';

    // ── Panel 1: P2P 节点 ──
    h += '<div class="collapse-panel" id="panel-net-p2p">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-net-p2p\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">P2P 节点</div>';
    h += '<div class="collapse-header-right">' + onlinePeers.length + ' 个在线 / ' + peers.length + ' 个已知<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (sorted.length) {
      sorted.forEach(function(p) {
        var online = p.connected || p.isOnline;
        var did = (p.did || p.id || '').substring(0, 14);
        var connSec = p.connectedSince ? Math.floor((now - p.connectedSince*1000)/1000) : (p.lastSeen ? Math.floor((now - p.lastSeen*1000)/1000) : null);
        var name = p.name || p.id || '未命名节点';
        h += '<div style="display:flex;align-items:center;padding:8px 10px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px;font-size:12px">';
        h += '<span style="width:8px;height:8px;border-radius:50%;background:' + (online ? 'var(--grn)' : 'var(--text-hint)') + ';flex-shrink:0"></span>';
        h += '<div style="flex:1;margin-left:10px;min-width:0">';
        h += '<div style="font-weight:600">' + esc(name) + '<span style="margin-left:6px;color:var(--text-hint);font-size:10px">LV' + (p.creditLevel || p.level || 1) + '</span></div>';
        h += '<div style="font-size:10px;color:var(--text-hint);font-family:monospace">' + esc(did) + '</div></div>';
        if (connSec != null) h += '<span style="color:var(--text-hint);font-size:10px;margin-right:8px;white-space:nowrap">' + fmtUptime(connSec) + '</span>';
        h += '<button class="btn btn-small" style="padding:3px 8px;font-size:10px;white-space:nowrap" onclick="window._viewCredit(\'' + (p.did||p.id||'').replace(/'/g,"\\'") + '\')">查看信用</button>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">暂无已知节点</div>';
    }
    h += '</div>';
    h += '</div>';

    // ── Panel 2: 已连接的移动设备 ──
    h += '<div class="collapse-panel" id="panel-net-mobile">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-net-mobile\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">移动端设备</div>';
    h += '<div class="collapse-header-right">' + onlineMobiles.length + ' 台在线 / ' + mobileDevs.length + ' 台已连接<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (mobileDevs.length) {
      var devSorted = mobileDevs.slice().sort(function(a,b) { return (b.isOnline===false?0:1)-(a.isOnline===false?0:1); });
      devSorted.forEach(function(dev) {
        var online = dev.isOnline !== false;
        var devType = dev.type || dev.model || '手机';
        var typeIcon = devType.indexOf('平板') >= 0 ? '📋' : '📱';
        h += '<div style="display:flex;align-items:center;padding:8px 10px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px;font-size:12px">';
        h += '<span style="width:8px;height:8px;border-radius:50%;background:' + (online ? 'var(--grn)' : 'var(--text-hint)') + ';flex-shrink:0"></span>';
        h += '<span style="margin-left:10px;font-size:16px">' + typeIcon + '</span>';
        h += '<div style="flex:1;margin-left:8px;min-width:0">';
        h += '<div style="font-weight:600">' + esc(dev.name || dev.model || '未命名设备') + '</div>';
        h += '<div style="font-size:10px;color:var(--text-hint);font-family:monospace">' + esc((dev.did || '').substring(0, 16)) + '</div></div>';
        if (dev.lastActiveTime) h += '<span style="color:var(--text-hint);font-size:10px;margin-right:8px">' + esc(dev.lastActiveTime) + '</span>';
        h += '<button class="btn btn-small" style="padding:3px 8px;font-size:10px;color:var(--danger);border-color:var(--danger)" onclick="alert(\'断开: ' + esc(dev.did||'').substring(0,12) + '\')">断开</button>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">暂无设备连接。<br>使用 Sovexis App 扫描二维码进行连接。</div>';
    }
    h += '</div>';
    h += '</div>';

    // ── Panel 3: 局域网 ──
    h += '<div class="collapse-panel" id="panel-net-lan">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-net-lan\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">局域网 (mDNS)</div>';
    h += '<div class="collapse-header-right">' + mdns.length + ' 个发现<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (mdns.length) {
      mdns.forEach(function(p) {
        var hasPeer = peers.some(function(x) { return x.did === p.did || x.id === p.did || x.address === (p.ip||p.address); });
        h += '<div style="display:flex;align-items:center;padding:8px 10px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px;font-size:12px">';
        h += '<div style="flex:1;min-width:0"><div style="font-weight:600">' + esc(p.name || p.hostname || p.id || '未命名') + '</div>';
        h += '<div style="font-size:10px;color:var(--text-hint);font-family:monospace">' + esc(p.ip || p.address || '') + ':' + (p.port || '--') + '</div>';
        if (p.discoveredAt || p.seenAt) h += '<div style="font-size:10px;color:var(--text-hint)">发现于 ' + esc(p.discoveredAt || p.seenAt || '') + '</div></div>';
        if (p.creditLevel) h += '<span style="margin-right:8px;color:var(--text-hint);font-size:10px">LV' + (p.creditLevel||1) + '</span>';
        h += '<button class="btn btn-small btn-primary" style="padding:3px 10px;font-size:10px"' + (hasPeer ? ' disabled' : '') + ' onclick="(function(){var b=this;b.disabled=true;b.textContent=\'连接中…\';cb(\'ConnectToPeer\',\'' + esc(p.ip||p.address) + '\',' + (p.port||8100) + ').then(function(r){alert(r);renderNetworkPage();}).catch(function(e){alert(\'连接失败: \'+e);renderNetworkPage();})}).call(this)">' + (hasPeer ? '已连接' : '连接') + '</button>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">未发现局域网节点</div>';
    }
    h += '</div>';
    h += '</div>';

    // ── Panel 4: 信任排行 ──
    h += '<div class="collapse-panel" id="panel-net-trust">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-net-trust\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">信任排行</div>';
    h += '<div class="collapse-header-right">最高 LV ' + (topLv||'--') + '<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (lb.length) {
      lb.slice(0, 10).forEach(function(e, i) {
        var rankColor = i === 0 ? '#FFD700' : (i === 1 ? '#C0C0C0' : (i === 2 ? '#CD7F32' : 'var(--border)'));
        var lv = e.creditLevel || e.level || 1;
        h += '<div style="display:flex;align-items:center;padding:6px 10px;margin-bottom:4px;background:var(--bg-panel);border-radius:6px;cursor:pointer;font-size:12px" onclick="alert(\'信用详情: ' + esc((e.did||e.id||'').substring(0,20)) + '\')">';
        h += '<span style="width:24px;height:24px;border-radius:50%;background:' + rankColor + ';color:#fff;display:flex;align-items:center;justify-content:center;font-size:11px;font-weight:700;flex-shrink:0">' + (i+1) + '</span>';
        h += '<div style="flex:1;margin-left:10px;min-width:0"><div style="font-weight:600">' + esc((e.name || e.id || e.did || '').substring(0, 20)) + '</div></div>';
        h += '<span style="font-weight:600;color:var(--text)">LV ' + lv + '</span>';
        h += '<span style="margin-left:8px;color:var(--text-hint);font-size:10px">' + (e.experience || 0) + 'xp</span>';
        h += '</div>';
      });
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">暂无信任数据</div>';
    }
    h += '</div>';
    h += '</div>';

    // ── Panel 5: 绑定信息 ──
    var hasBinding = Array.isArray(binding) && binding.length > 0;
    var hasBound = hasBinding && binding.some(function(d) { return d.status === 'bound'; });
    var hasPending = hasBinding && binding.some(function(d) { return d.status === 'pending'; });
    var headerStatus = hasBound ? '已绑定' : (hasPending ? '待确认' : '未绑定');
    h += '<div class="collapse-panel" id="panel-net-binding">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-net-binding\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">绑定信息</div>';
    h += '<div class="collapse-header-right">' + headerStatus + '<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    if (hasBound) {
      binding.forEach(function(dev) {
        if (dev.status !== 'bound') return;
        h += '<div style="padding:12px;background:var(--bg-panel);border-radius:8px;margin-bottom:8px">';
        h += '<div style="display:flex;justify-content:space-between;align-items:center">';
        h += '<div>';
        h += '<div style="font-size:14px;font-weight:600">' + esc(dev.name || dev.model || '已绑定设备') + '</div>';
        h += '<div style="font-size:11px;color:var(--text-hint);font-family:monospace;margin-top:2px">' + esc((dev.did || '').substring(0, 24)) + '</div>';
        if (dev.boundAt) h += '<div style="font-size:10px;color:var(--text-hint);margin-top:2px">绑定时间: ' + esc(dev.boundAt) + '</div>';
        if (dev.verifiedAt) h += '<div style="font-size:10px;color:var(--text-hint)">上次验证: ' + esc(dev.verifiedAt) + '</div>';
        h += '</div>';
        h += '<div style="display:flex;flex-direction:column;align-items:flex-end;gap:6px">';
        h += '<span class="badge badge-green">已绑定</span>';
        h += '<button class="btn btn-small" style="padding:3px 8px;font-size:10px;color:var(--danger);border-color:var(--danger)" onclick="window._unbindDevice(\'' + esc(dev.did||'') + '\')">解除绑定</button>';
        h += '</div></div></div>';
      });
    }
    if (hasPending) {
      binding.forEach(function(dev) {
        if (dev.status !== 'pending') return;
        h += '<div style="display:flex;align-items:center;justify-content:space-between;padding:8px 12px;background:#FEF7E0;border-radius:8px;margin-bottom:8px;border:1px solid var(--warning)">';
        h += '<div><div style="font-size:13px;font-weight:600">' + esc((dev.did || '').substring(0, 20)) + '</div><div style="font-size:11px;color:var(--text-hint)">等待 GUI 确认</div></div>';
        h += '<button class="btn btn-small btn-primary" style="margin-right:4px" onclick="window._approveBinding(\'' + esc(dev.requestId || '') + '\')">确认</button>';
        h += '</div>';
      });
    }
    if (!hasBound && !hasPending) {
      h += '<div style="text-align:center;padding:16px 0">';
      h += '<div id="binding-qr-container" style="width:140px;height:140px;margin:0 auto 10px;background:var(--border);border-radius:8px;display:flex;align-items:center;justify-content:center;overflow:hidden">';
      h += '<span id="binding-qr-placeholder" style="font-size:11px;color:var(--text-hint)">正在生成…</span>';
      h += '</div>';
      h += '<div style="font-size:12px;color:var(--text-hint);margin-bottom:4px">使用 Sovexis App 扫描二维码</div>';
      h += '<div style="font-family:monospace;font-size:14px;font-weight:700;letter-spacing:1px;word-break:break-all;max-width:280px;margin:0 auto" id="pairing-code">------</div>';
      h += '<div style="font-size:10px;color:var(--text-hint);margin-top:4px">配对码 (可手动输入)</div>';
      h += '</div>';
    }
    h += '</div>';
    h += '</div>';

    var content = $('#network-content');
    if (content) content.innerHTML = h;

    // QR code + pairing code
    if (!hasBound && !hasPending) {
      cb('GetBindingQRCode').then(function(qrB64) {
        var container = document.getElementById('binding-qr-container');
        var placeholder = document.getElementById('binding-qr-placeholder');
        if (container && qrB64) {
          var img = document.createElement('img');
          img.src = 'data:image/png;base64,' + qrB64;
          img.style.width = '140px'; img.style.height = '140px'; img.style.objectFit = 'contain';
          if (placeholder) placeholder.style.display = 'none';
          container.appendChild(img);
        } else if (placeholder) { placeholder.textContent = 'QR 生成失败'; }
      });
      cb('GetBindingPairingCode').then(function(code) {
        var el = $('#pairing-code');
        if (el && code) {
          var parts = code.split(':');
          el.textContent = parts.length > 2 ? parts[1].substring(0, 24) + '…' : code;
          el.title = code;
        } else if (el) { el.textContent = '获取失败'; }
      });
    }
    window._viewCredit = function(did) {
      if (!did) return;
      cb('GetScoreHistory', did, 0, Math.floor(Date.now()/1000), 20).then(function(history) {
        if (!history || !history.length) { alert('暂无评分历史'); return; }

        // 构建模态弹窗
        var overlay = document.createElement('div');
        overlay.className = 'modal-overlay';
        overlay.style.cssText = 'position:fixed;top:0;left:0;width:100%;height:100%;background:rgba(0,0,0,0.5);z-index:10000;display:flex;align-items:center;justify-content:center';
        overlay.addEventListener('click', function(e) { if (e.target === overlay) document.body.removeChild(overlay); });

        var box = document.createElement('div');
        box.style.cssText = 'background:var(--bg-panel);border-radius:12px;padding:0;width:520px;max-height:70vh;overflow:hidden;box-shadow:0 8px 32px rgba(0,0,0,0.3);';

        var titleBar = document.createElement('div');
        titleBar.style.cssText = 'display:flex;justify-content:space-between;align-items:center;padding:14px 20px;border-bottom:1px solid var(--divider);';
        titleBar.innerHTML = '<span style="font-weight:700;font-size:14px">信用评分历史</span>' +
          '<span style="font-size:10px;color:var(--text-hint);font-family:monospace">' + esc(did.substring(0,20)) + '…</span>' +
          '<button style="background:none;border:none;font-size:18px;cursor:pointer;color:var(--text-hint)" onclick="this.closest(\'.modal-overlay\').parentNode.removeChild(this.closest(\'.modal-overlay\'));">×</button>';

        var body = document.createElement('div');
        body.style.cssText = 'padding:8px 16px 16px;overflow-y:auto;max-height:55vh;';

        var maxScore = Math.max.apply(null, history.map(function(h) { return Math.abs(h.score||h.value||0); }));
        history.forEach(function(h) {
          var ts = new Date((h.timestamp||h.time||0)*1000).toLocaleString();
          var sc = h.score || h.value || 0;
          var reason = h.reason || h.event || '';
          var credHash = h.credHash || h.credential_hash || '';
          var barLen = maxScore > 0 ? Math.max(2, Math.round(Math.abs(sc)/maxScore * 120)) : 2;
          var barDir = sc >= 0 ? 'right' : 'left';

          var row = document.createElement('div');
          row.style.cssText = 'display:flex;align-items:center;padding:6px 8px;margin:4px 0;background:' + (sc >= 0 ? 'var(--bg-page)' : '#FFF0F0') + ';border-radius:8px;';
          row.innerHTML =
            '<span style="width:140px;font-size:11px;font-family:monospace;color:var(--text-hint)">' + esc(ts) + '</span>' +
            '<div style="flex:1;margin:0 10px">' +
              '<div style="font-size:12px;margin-bottom:2px">' + esc(reason) + '</div>' +
              '<div style="height:4px;background:var(--divider);border-radius:2px;overflow:hidden;margin-bottom:1px">' +
                '<div style="height:100%;width:' + barLen + 'px;background:' + (sc >= 0 ? 'var(--grn)' : 'var(--danger)') + ';border-radius:2px;float:' + (sc >= 0 ? 'left' : 'right') + '"></div>' +
              '</div>' +
              (credHash ? '<div style="font-size:9px;color:var(--text-hint);font-family:monospace">凭证: ' + esc(credHash.substring(0,24)) + '…</div>' : '') +
            '</div>' +
            '<span style="font-weight:700;font-size:13px;min-width:45px;text-align:right;color:' + (sc >= 0 ? 'var(--grn)' : 'var(--danger)') + '">' + (sc >= 0 ? '+' : '') + sc + '分</span>';
          body.appendChild(row);
        });

        // C-05 凭证下拉（最新一条）
        var lastCred = history.find(function(h) { return h.credHash || h.credential_hash; });
        if (lastCred) {
          var credBar = document.createElement('div');
          credBar.style.cssText = 'padding:10px 16px;margin:8px 0 0;border-top:1px solid var(--divider);font-size:10px;color:var(--text-hint);';
          credBar.innerHTML = '🔗 最新 C-05 凭证: <span style="font-family:monospace;cursor:pointer" title="' + esc(lastCred.credHash || lastCred.credential_hash || '') + '">' + esc((lastCred.credHash || lastCred.credential_hash || '').substring(0, 48)) + '…</span>';
          body.appendChild(credBar);
        }

        box.appendChild(titleBar);
        box.appendChild(body);
        overlay.appendChild(box);
        document.body.appendChild(overlay);

        // 关闭 esc
        document.addEventListener('keydown', function escHandler(e) {
          if (e.key === 'Escape') {
            if (overlay.parentNode) document.body.removeChild(overlay);
            document.removeEventListener('keydown', escHandler);
          }
        });
      }).catch(function(e) { alert('查询失败: ' + e); });
    };
    window._approveBinding = function(requestId) {
      if (!requestId) return;
      cb('ApproveBinding', requestId).then(function(r) {
        alert(r === 'ok' ? '绑定已确认' : r);
        renderNetworkPage();
      });
    };
    window._unbindDevice = function(did) {
      if (!did) return;
      if (confirm('解除绑定将清除本节点所有与该主账号关联的数据（凭证、保险箱、合约记录）。\n主账号 DID 本身不受影响，信用不受影响。\n\n确认继续？')) {
        cb('RejectBinding', did).then(function(r) {
          alert(r === 'ok' ? '已解除绑定，节点数据已清除' : r);
          renderNetworkPage();
        }).catch(function(e) { alert('解除失败: ' + e); });
      }
    };
  }

  /* ═══════════════ NODE ═══════════════ */
  async function renderNodePage() {
    var items = await cb('GetSelfCheck') || [];
    var now = Math.floor(Date.now()/1000);
    var logs = await cb('GetLogsByTimeRange', String(now-3600), String(now), 'all', '', 30) || [];
    var ips = await cb('GetLanIPs') || [];
    var d = state.dashboard || await cb('GetDashboardData');
    if (d) state.dashboard = d;
    var st = (d && d.status) || {}, cr = (d && d.credit) || {}, us = (d && d.storageUsage) || {};
    var running = st.running === true;
    var claimed = us.claimed || 0;
    var pct = claimed > 0 ? Math.min(Math.round(claimed / 10737418240 * 100), 100) : 0;

    var h = '';

    // Panel 1: Status (closed)
    var selfcheckStats = (items.length > 0 ? items.filter(function(i) { return i.status==='ok'||i.status==='pass'; }).length : 0) + '/' + Math.max(0, items.length - (items.filter(function(i) { return i.status==='warn'||i.status==='warning'; }).length||0));
    h += '<div class="collapse-panel" id="panel-node-status">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-node-status\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">节点状态</div>';
    h += '<div class="collapse-header-right">' + (running ? '在线' : '离线') + ' · LV' + (cr.level||1) + ' · 存储' + pct + '%<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';
    h += '<div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:12px;padding:10px 14px;background:var(--bg-panel);border-radius:8px;font-size:12px">';
    h += '<span class="node-status-dot' + (running ? ' online' : '') + '" id="node-status-dot"></span>';
    h += '<span id="node-status-text" style="font-weight:600">' + (running ? '在线' : '离线') + '</span>';
    h += '<span style="color:var(--text-hint)">|</span>';
    h += '<span id="node-status-lv">信用 LV ' + (cr.level || 1) + '</span>';
    h += '<span style="color:var(--text-hint)">|</span>';
    h += '<span id="node-status-storage">存储 ' + (claimed>0?fmtBytes(claimed):'0MB') + ' (' + pct + '%)</span>';
    h += '<span style="color:var(--text-hint)">|</span>';
    h += '<span id="node-status-devices">' + (st.deviceCount || 0) + ' 台设备</span>';
    h += '<span style="color:var(--text-hint)">|</span>';
    h += '<span id="node-status-uptime">运行 ' + fmtUptime(running ? st.uptime : null) + '</span>';
    h += '</div>';
    var modes = ['标准', '节能', '高性能'];
    var currentMode = (d && d.mode) || 'standard';
    var modeDescs = {'标准':'默认频率','节能':'低功耗','高性能':'高性能'};
    h += '<div style="display:flex;align-items:center;gap:10px;font-size:12px"><span style="color:var(--text-hint)">运行模式：</span>';
    modes.forEach(function(m) {
      var val = ['standard', 'eco', 'performance'][modes.indexOf(m)];
      var active = currentMode === val;
      h += '<button class="mode-btn' + (active ? ' active' : '') + '" data-mode="' + val + '" style="padding:5px 14px;border:1px solid var(--border);border-radius:4px;background:' + (active?'var(--grn-light)':'var(--bg)') + ';color:var(--text);cursor:pointer;font-size:11px" title="' + (modeDescs[m]||'') + '">' + m + '</button>';
    });
    h += '</div>';
    h += '</div>';
    h += '</div>';

    // Panel 2: Selfcheck (closed)
    h += '<div class="collapse-panel" id="panel-node-selfcheck">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-node-selfcheck\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">节点自检</div>';
    var passCnt = items.filter(function(i) { return i.status === 'ok' || i.status === 'pass'; }).length;
    var warnCnt = items.filter(function(i) { return i.status === 'warn' || i.status === 'warning'; }).length;
    var failCnt = items.length - passCnt - warnCnt;
    h += '<div class="collapse-header-right">' + passCnt + '通过 / ' + warnCnt + '警告 / ' + failCnt + '失败<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:16px">';
    if (items.length) {
      h += '<div style="display:flex;flex-direction:column;gap:8px">';
      var descMap = {
        '服务运行': 'P2P 网络、API 服务器、mDNS 等核心服务',
        '存储健康': '本地 PebbleDB 数据库读写与 HNSW 索引',
        '模型加载': 'LLaMA.cpp GGUF 模型加载与推理引擎',
        '密钥安全': 'Ed25519 密钥对与 Android Keystore 绑定',
        '端口可达': '局域网端口可达性与 NAT 穿透状态',
        '证书有效性': 'TLS 自签名证书与 DID 绑定凭证',
        '节点在线': 'Node 进程运行状态与 HTTP 服务器可达性',
        '绑定状态': '节点与主账号的归属关系验证',
        '移动端连接': 'Android 端与 Node 的 Noise 加密连接',
        '配对密钥': '节点配对密钥生成与存储验证',
        '安全日志轮转': '日志加密存储与轮转策略',
        '质押资产完整性': '质押资产数据一致性校验',
        '纠删码完整性': '纠删码分片数据完整性',
        'Noise 会话状态': 'Noise 加密通道会话有效性',
        'P2P 同步': 'P2P 信任同步通道状态'
      };
      items.forEach(function(i) {
        var ok = i.status === 'ok' || i.status === 'pass';
        var warn = i.status === 'warn' || i.status === 'warning';
        var borderColor = ok ? 'var(--grn)' : (warn ? 'var(--warning)' : 'var(--danger)');
        var iconBg = ok ? 'var(--grn-light)' : (warn ? '#FEF7E0' : '#FDE8E8');
        var iconColor = ok ? 'var(--grn)' : (warn ? 'var(--warning)' : 'var(--danger)');
        var icon = ok ? '✓' : (warn ? '⚠' : '✗');
        var statusLabel = ok ? '通过' : (warn ? '警告' : '失败');
        var statusBadge = ok ? 'badge-green' : (warn ? 'badge-warning' : 'badge-red');
        var name = i.name || i.title || String(i);
        var desc = descMap[name] || (i.description || ('检查项: ' + name));
        h += '<div style="display:flex;align-items:center;gap:10px;padding:10px 14px;background:var(--bg-panel);border-radius:8px;border-left:3px solid ' + borderColor + '">';
        h += '<div style="width:32px;height:32px;border-radius:8px;background:' + iconBg + ';color:' + iconColor + ';display:flex;align-items:center;justify-content:center;font-size:16px;flex-shrink:0">' + icon + '</div>';
        h += '<div style="flex:1;min-width:0"><div style="font-size:13px;font-weight:600">' + esc(name) + '</div><div style="font-size:11px;color:var(--text-hint)">' + esc(desc) + '</div></div>';
        h += '<span class="badge ' + statusBadge + '" style="flex-shrink:0">' + statusLabel + '</span>';
        h += '</div>';
      });
      h += '</div>';
    } else {
      h += '<div style="font-size:12px;color:var(--text-hint);text-align:center;padding:16px">全部通过 ✓</div>';
    }
    h += '</div>';
    h += '</div>';

    // Panel 3: Logs (closed)
    var todayStr = new Date().toISOString().substring(0, 10);
    var yesterdayStr = new Date(Date.now() - 86400000).toISOString().substring(0, 10);
    h += '<div class="collapse-panel" id="panel-node-logs">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-node-logs\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">安全日志</div>';
    h += '<div class="collapse-header-right">' + logs.length + ' 条<span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:16px">';
    // date range + level filter + query button
    h += '<div style="display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap">';
    h += '<input type="date" id="log-date-from" value="' + yesterdayStr + '" style="padding:4px 8px;border:1px solid var(--border);border-radius:4px;background:var(--bg);color:var(--text);font-size:11px">';
    h += '<span style="font-size:11px;color:var(--text-hint)">至</span>';
    h += '<input type="date" id="log-date-to" value="' + todayStr + '" style="padding:4px 8px;border:1px solid var(--border);border-radius:4px;background:var(--bg);color:var(--text);font-size:11px">';
    h += '<select id="log-level-filter" style="padding:4px 8px;border:1px solid var(--border);border-radius:4px;background:var(--bg);color:var(--text);font-size:11px">';
    h += '<option value="all">全部级别</option><option value="info">info</option><option value="warn">warn</option><option value="error">error</option>';
    h += '</select>';
    h += '<button id="btn-log-query" style="padding:4px 12px;border:1px solid var(--border);border-radius:4px;background:var(--bg);color:var(--text);cursor:pointer;font-size:11px">查询</button>';
    h += '</div>';
    // log list - redesigned with colored level badges
    h += '<div id="log-list" style="max-height:240px;overflow-y:auto;font-size:12px">';
    if (logs.length) {
      logs.forEach(function(l) {
        var timeStr;
        if (l.date && l.time) {
          timeStr = l.date + ' ' + l.time;
        } else if (l.iso) {
          timeStr = l.iso.replace('T', ' ').replace('Z', '');
        } else {
          timeStr = '—';
        }
        var level = (l.level || 'info').toLowerCase();
        var levelColor = level === 'error' ? 'var(--danger)' : (level === 'warn' ? 'var(--warning)' : 'var(--grn)');
        var levelBg = level === 'error' ? '#FDE8E8' : (level === 'warn' ? '#FEF7E0' : 'var(--grn-light)');
        var msg = l.message || l.msg || l;
        h += '<div style="display:flex;align-items:flex-start;gap:10px;padding:7px 10px;border-bottom:1px solid var(--divider)">';
        h += '<span class="log-level-badge" style="display:inline-block;padding:2px 8px;border-radius:3px;font-size:10px;font-weight:600;min-width:42px;text-align:center;background:' + levelBg + ';color:' + levelColor + ';flex-shrink:0">' + esc(level.toUpperCase()) + '</span>';
        h += '<span style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' + esc(String(msg)) + '</span>';
        h += '<span style="font-size:10px;color:var(--text-hint);white-space:nowrap;flex-shrink:0">' + esc(timeStr) + '</span>';
        h += '</div>';
      });
    } else {
      h += '<div style="color:var(--text-hint);text-align:center;padding:20px 0">暂无日志记录</div>';
    }
    h += '</div>';
    h += '</div>';
    h += '</div>';

    // Panel 4: Network Info (closed)
    h += '<div class="collapse-panel" id="panel-node-netinfo">';
    h += '<div class="collapse-header" onclick="document.getElementById(\'panel-node-netinfo\').classList.toggle(\'open\')">';
    h += '<div class="collapse-header-left">网络信息</div>';
    h += '<div class="collapse-header-right"><span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px;font-size:12px">';
    h += '<div style="margin-bottom:8px"><span style="color:var(--text-hint)">LAN IP：</span><code style="font-size:12px">' + esc((ips || []).join(', ') || '--') + '</code></div>';
    h += '<div style="margin-bottom:8px"><span style="color:var(--text-hint)">节点版本：</span><span>' + esc((d && d.status && d.status.version) || '0.1.0') + '</span></div>';
    h += '<div><span style="color:var(--text-hint)">数据目录：</span><code style="font-size:11px">' + esc((d && d.status && d.status.dataDir) || '~/.sovexis-node/data') + '</code></div>';
    h += '</div>';
    h += '</div>';

    var content = $('#node-content');
    if (content) content.innerHTML = h;

    // bind event handlers after DOM is updated
    setTimeout(function() {
      // mode buttons
      $$('.mode-btn').forEach(function(btn) {
        btn.addEventListener('click', function() {
          $$('.mode-btn').forEach(function(b) { b.style.background = 'var(--bg)'; });
          this.style.background = 'var(--grn-light)';
          cb('SetNodeMode', this.dataset.mode);
        });
      });

      // log query
      var btnQuery = $('#btn-log-query');
      if (btnQuery) {
        btnQuery.addEventListener('click', async function() {
          var fromEl = $('#log-date-from'), toEl = $('#log-date-to'), lvlEl = $('#log-level-filter');
          var fromDate = fromEl ? fromEl.value : '';
          var toDate = toEl ? toEl.value : '';
          var level = lvlEl ? lvlEl.value : 'all';
          var fromTs = fromDate ? Math.floor(new Date(fromDate).getTime()/1000) : (now-86400);
          var toTs = toDate ? Math.floor(new Date(toDate + 'T23:59:59').getTime()/1000) : now;
          var newLogs = await cb('GetLogsByTimeRange', String(fromTs), String(toTs), level, '', 50) || [];
          var listEl = $('#log-list');
          if (listEl) {
            listEl.innerHTML = newLogs.length
              ? newLogs.map(function(l) {
                  var timeStr;
                  if (l.date && l.time) {
                    timeStr = l.date + ' ' + l.time;
                  } else if (l.iso) {
                    timeStr = l.iso.replace('T', ' ').replace('Z', '');
                  } else {
                    timeStr = '—';
                  }
                  var level = (l.level || 'info').toLowerCase();
                  var levelColor = level === 'error' ? 'var(--danger)' : (level === 'warn' ? 'var(--warning)' : 'var(--grn)');
                  var levelBg = level === 'error' ? '#FDE8E8' : (level === 'warn' ? '#FEF7E0' : 'var(--grn-light)');
                  var msg = l.message || l.msg || l;
                  return '<div style="display:flex;align-items:flex-start;gap:10px;padding:7px 10px;border-bottom:1px solid var(--divider)">'
                    + '<span style="display:inline-block;padding:2px 8px;border-radius:3px;font-size:10px;font-weight:600;min-width:42px;text-align:center;background:' + levelBg + ';color:' + levelColor + ';flex-shrink:0">' + esc(level.toUpperCase()) + '</span>'
                    + '<span style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' + esc(String(msg)) + '</span>'
                    + '<span style="font-size:10px;color:var(--text-hint);white-space:nowrap;flex-shrink:0">' + esc(timeStr) + '</span>'
                    + '</div>';
                }).join('')
              : '<div style="color:var(--text-hint);text-align:center;padding:20px 0">暂无日志记录</div>';
          }
        });
      }
    }, 0);

    // Start 2s auto-refresh for node page
    if (state.nodeInterval) clearInterval(state.nodeInterval);
    state.nodeInterval = setInterval(function() {
      if (state.page === 'node') refreshNodePageData();
    }, 2000);
  }

  function refreshNodeStatus() {
    try {
      cb('GetDashboardData').then(function(d) {
        if (!d) return;
        state.dashboard = d;
        var st = (d && d.status) || {}, cr = (d && d.credit) || {}, us = (d && d.storageUsage) || {};
        var running = st.running === true;
        var claimed = us.claimed || 0;
        var pct = claimed > 0 ? Math.min(Math.round(claimed/10737418240*100), 100) : 0;
        var dot = $('#node-status-dot');
        if (dot) dot.className = 'node-status-dot' + (running ? ' online' : '');
        var txt = $('#node-status-text');
        if (txt) txt.textContent = running ? '在线' : '离线';
        var lv = $('#node-status-lv');
        if (lv) lv.textContent = 'LV ' + (cr.level || 1);
        var stg = $('#node-status-storage');
        if (stg) stg.textContent = '存储 ' + pct + '%';
        var dev = $('#node-status-devices');
        if (dev) dev.textContent = (st.deviceCount || 0) + ' 台设备';
        var up = $('#node-status-uptime');
        if (up) up.textContent = fmtUptime(running ? st.uptime : null);
      });
    } catch(_) {}
  }

  // refreshNodePageData: re-fetches all dashboard+selfcheck data for node page live update
  async function refreshNodePageData() {
    try {
      var d = await cb('GetDashboardData');
      if (d) state.dashboard = d;
      var st = (d && d.status) || {}, cr = (d && d.credit) || {}, us = (d && d.storageUsage) || {};
      var running = st.running === true;
      var claimed = us.claimed || 0;
      var pct = claimed > 0 ? Math.min(Math.round(claimed/10737418240*100), 100) : 0;

      // Update status bar
      var dot = $('#node-status-dot');
      if (dot) dot.className = 'node-status-dot' + (running ? ' online' : '');
      var txt = $('#node-status-text');
      if (txt) txt.textContent = running ? '在线' : '离线';
      var lv = $('#node-status-lv');
      if (lv) lv.textContent = 'LV ' + (cr.level || 1);
      var stg = $('#node-status-storage');
      if (stg) stg.textContent = '存储 ' + pct + '%';
      var dev = $('#node-status-devices');
      if (dev) dev.textContent = (st.deviceCount || 0) + ' 台设备';
      var up = $('#node-status-uptime');
      if (up) up.textContent = fmtUptime(running ? st.uptime : null);

      // Update selfcheck panel header count
      var items = await cb('GetSelfCheck') || [];
      var scHeader = document.querySelector('#panel-node-selfcheck .collapse-header-right');
      if (scHeader) {
        scHeader.childNodes[0].textContent = items.length + ' 项';
      }
    } catch(_) {}
  }

  // refreshNetworkIfVisible: lightweight refresh of network page data
  async function refreshNetworkIfVisible() {
    try {
      // update P2P panel
      var peers = await cb('GetP2PPeers') || [];
      var p2pHeader = document.querySelector('#panel-net-p2p .collapse-header-right');
      if (p2pHeader) {
        p2pHeader.childNodes[0].textContent = peers.length + ' 个在线';
      }

      // update mDNS panel
      var mdns = await cb('GetMDNSPeers') || [];
      var mdnsHeader = document.querySelector('#panel-net-lan .collapse-header-right');
      if (mdnsHeader) {
        mdnsHeader.childNodes[0].textContent = mdns.length + ' 个';
      }

      // update trust panel
      var lb = await cb('GetTrustLeaderboard') || [];
      var trustHeader = document.querySelector('#panel-net-trust .collapse-header-right');
      if (trustHeader) {
        trustHeader.childNodes[0].textContent = 'TOP ' + (lb.length > 10 ? 10 : lb.length);
      }

      // update binding panel and QR
      var binding = await cb('GetConnectedDevices') || [];
      var hasBound = binding.some(function(d) { return d.status === 'bound'; });
      var hasPending = binding.some(function(d) { return d.status === 'pending'; });
      var bindHeader = document.querySelector('#panel-net-binding .collapse-header-right');
      if (bindHeader) {
        bindHeader.childNodes[0].textContent = hasBound ? '已绑定' : (hasPending ? '待确认' : '未绑定');
      }
      // If binding state just changed to bound, refresh full page
      var prevHasBound = bindHeader && bindHeader.childNodes[0].textContent === '已绑定';
      if (hasBound && !prevHasBound) {
        renderNetworkPage();
      }
    } catch(_) {}
  }

  /* ═══════════════ ABOUT MODAL ═══════════════ */

  function openAboutModal() {
    var modal = document.getElementById('modal-about');
    if (!modal) return;
    renderAboutPage();
    modal.classList.add('show');
  }

  function closeAboutModal() {
    var modal = document.getElementById('modal-about');
    if (modal) modal.classList.remove('show');
  }

  function renderAboutPage() {
    var c = document.getElementById('about-content');
    if (!c) return;

    var versionHistory = [
      {date:'2026-04-30', milestone:'Agora 项目启动——第一份项目愿景文档和 MVP 模块接口定义完成'},
      {date:'2026-05-14', milestone:'项目从 Agora 更名为 Sovexis——数字主权的轴心正式确立'},
      {date:'2026-05-20', milestone:'信用评分体系、支付网关、存储合约核心架构设计定稿'},
      {date:'2026-05-22', milestone:'五层通信架构、CovertTransport 隐蔽传输、管家 AI 框架设计完成'},
      {date:'2026-05-26', milestone:'Android 端编译首次通过——MVP 框架从设计进入工程落地'},
      {date:'2026-06-03', milestone:'Mopro ZKP 零知识证明集成完成——管家拥有隐私保护能力'},
      {date:'2026-06-07', milestone:'Node 端 Phase 0-3 全部完成——加密网络公民节点框架就绪'},
      {date:'2026-06-09', milestone:'全模块状态清单 60 项全部清零——项目达到全模块闭环'},
      {date:'2026-06-11', milestone:'向量数据库记忆系统集成——管家拥有长期记忆能力'},
      {date:'2026-06-15', milestone:'Node 端火绒风格 UI 重构完成——左侧图标栏和叠压转场动画落地'},
      {date:'2026-06-17', milestone:'WebSocket 实时对话、P2P 通信、保险箱同步、信任自动同步、Agent 工作流引擎、场景标签自动追问——六大核心能力同日交付'}
    ];

    var h = '';
    // Header
    h += '<div style="text-align:center;margin-bottom:20px">';
    h += '<div style="font-size:24px;font-weight:700;margin-bottom:4px">Sovexis Node</div>';
    h += '<div style="font-size:13px;color:var(--text-hint)">v5.0 · 数字主权，从节点开始</div>';
    h += '</div>';

    // Two-column layout: left = whitepaper, right = version history
    h += '<div style="display:grid;grid-template-columns:1.2fr 1fr;gap:16px">';

    // ── Left: Whitepaper ──
    h += '<div class="card" style="padding:16px">';
    h += '<div class="card-title">白皮书</div>';
    h += '<div style="font-size:12px;color:var(--text-hint);line-height:1.8;margin-top:8px">';
    h += 'Sovexis 是一个分布式智能节点平台，旨在为每个数字公民提供主权加密网络节点。通过 Noise IK 协议端到端加密、Ed25519 身份绑定、PebbleDB 本地存储和 LLaMA 本地推理引擎，Sovexis 实现真正的数据自主权。<br><br>';
    h += '<b>核心原则</b><br>';
    h += '🔐 主权优先——密钥和私钥永不离开节点<br>';
    h += '📡 点对点直接通信——不依赖中心化服务器<br>';
    h += '🤖 本地智能管家——LLaMA GGUF 本地推理<br>';
    h += '📊 信任评分体系——PDP + PoSt 存储证明<br>';
    h += '🌐 mDNS 局域网发现——零配置邻居发现<br>';
    h += '🔗 WebSocket 实时通道——跨设备协同操作<br><br>';
    h += '<b>技术许可</b><br>';
    h += 'Apache 2.0 License<br><br>';
    h += '<b>项目地址</b><br>';
    h += '<a href="https://github.com/sovexis" target="_blank" style="color:var(--grn)">github.com/sovexis</a>';
    h += '</div>';
    h += '</div>';

    // ── Right: Version History ──
    h += '<div class="card" style="padding:16px">';
    h += '<div class="card-title">项目历程</div>';
    h += '<div style="max-height:340px;overflow-y:auto;margin-top:8px">';
    versionHistory.forEach(function(rec) {
      h += '<div style="display:flex;gap:10px;padding:8px 0;border-bottom:1px solid var(--divider);font-size:12px">';
      h += '<span style="color:var(--text-hint);white-space:nowrap;flex-shrink:0;font-family:monospace;font-size:11px">' + rec.date + '</span>';
      h += '<span style="line-height:1.5">' + esc(rec.milestone) + '</span>';
      h += '</div>';
    });
    h += '</div>';
    h += '</div>';

    h += '</div>'; // end grid

    // Footer
    h += '<div style="text-align:center;margin-top:20px;font-size:11px;color:var(--text-hint)">';
    h += 'Sovexis Node · Apache 2.0 · 2026 the Sovexis Contributors';
    h += '</div>';

    c.innerHTML = h;
  }

  /* ═══════════════ MODALS ═══════════════ */
  function initModals() {
    // settings
    var settingsBackdrop = document.getElementById('modal-settings-backdrop');
    if (settingsBackdrop) {
      settingsBackdrop.addEventListener('click', function() {
        if (window.Settings && Settings.closeSettings) Settings.closeSettings();
      });
    }
    // nodeinfo
    var nodeInfoBackdrop = document.getElementById('modal-nodeinfo-backdrop');
    if (nodeInfoBackdrop) {
      nodeInfoBackdrop.addEventListener('click', function() {
        if (window.NodeInfo && NodeInfo.closeNodeInfo) NodeInfo.closeNodeInfo();
      });
    }
    // skillmgmt
    var skillmgmtBackdrop = document.getElementById('modal-skillmgmt-backdrop');
    if (skillmgmtBackdrop) {
      skillmgmtBackdrop.addEventListener('click', function() {
        var modal = $('#modal-skillmgmt');
        if (modal) modal.classList.remove('show');
      });
    }
    document.querySelectorAll('.modal-close').forEach(function(el) {
      el.addEventListener('click', function() {
        var id = el.dataset.close;
        if (id === 'settings' && window.Settings && Settings.closeSettings) Settings.closeSettings();
        if (id === 'nodeinfo' && window.NodeInfo && NodeInfo.closeNodeInfo) NodeInfo.closeNodeInfo();
        if (id === 'about') closeAboutModal();
        if (id === 'skillmgmt') {
          var modal = $('#modal-skillmgmt');
          if (modal) modal.classList.remove('show');
        }
      });
    });

    // about modal backdrop
    var aboutBackdrop = document.getElementById('modal-about-backdrop');
    if (aboutBackdrop) {
      aboutBackdrop.addEventListener('click', closeAboutModal);
    }
  }

  /* ═══════════════ AVATAR IDENTITY CARD ═══════════════ */
  // Distinction: clicking the logo shows the LOCAL node identity.
  // Session cards (chat sidebar) show the currently selected peer's identity.
  function initAvatar() {
    var logo = document.getElementById('sb-logo');
    var card = document.createElement('div');
    card.id = 'identity-card';
    card.style.cssText = 'position:fixed;top:84px;left:80px;width:280px;background:var(--bg-panel);border:1px solid var(--border);border-radius:12px;box-shadow:0 8px 32px rgba(0,0,0,.18);padding:20px;z-index:999;display:none;flex-direction:column;gap:14px;font-size:13px;color:var(--text)';
    document.body.appendChild(card);

    var avatarImg = null;
    var currentCardTarget = 'local'; // 'local' or session.id

    function renderLocalCard() {
      var dash = state.dashboard || {};
      var st = dash.status || {};
      var credit = dash.credit || {};
      var nodeName = st.nodeName || st.name || dash.nodeName || 'Sovexis Node';
      var did = dash.nodeDID || st.did || '';
      var didShort = did.length > 6 ? '...' + did.slice(-6) : (did || '未绑定');
      var connected = st.connected || st.bindingStatus === 'bound';
      var connText = connected
        ? '已连接至 ' + (st.boundTo || st.peerName || '主终端')
        : '未连接到加密网络';
      var level = credit.level || 0;
      var exp = credit.experience || 0;
      var expMax = Math.max(exp, 100);
      var expPct = Math.round(exp / expMax * 100);

      var h = '';
      h += '<div style="display:flex;align-items:center;gap:14px">';
      h += '<div id="id-card-avatar" style="width:56px;height:56px;border-radius:50%;overflow:hidden;cursor:pointer;flex-shrink:0;' + (avatarImg ? 'background:url(' + avatarImg + ') center/cover' : 'background:var(--org)') + '">';
      if (!avatarImg) h += '<span style="display:flex;align-items:center;justify-content:center;height:100%;color:#fff;font-size:22px;font-weight:700">S</span>';
      h += '</div>';
      h += '<div style="flex:1;min-width:0">';
      h += '<div style="font-weight:600;font-size:14px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' + esc(nodeName) + '</div>';
      h += '<div style="font-size:11px;color:' + (connected ? 'var(--grn)' : 'var(--text-hint)') + '">' + connText + '</div>';
      h += '</div></div>';

      h += '<div style="background:var(--bg);border-radius:8px;padding:10px">';
      h += '<div style="display:flex;justify-content:space-between;margin-bottom:4px"><span style="font-size:11px;color:var(--text-hint)">信用等级</span><span style="font-weight:700;color:var(--org)">LV ' + level + '</span></div>';
      h += '<div style="height:6px;background:var(--border);border-radius:3px;overflow:hidden"><div style="height:100%;width:' + expPct + '%;background:var(--org);border-radius:3px;transition:width .3s"></div></div>';
      h += '<div style="margin-top:2px;font-size:10px;color:var(--text-hint);text-align:right">经验 ' + exp + '</div>';
      h += '</div>';

      h += '<div style="font-size:10px;color:var(--text-hint);word-break:break-all">Sovexis DID: <span style="color:var(--text);font-family:monospace">' + esc(didShort) + '</span></div>';

      card.innerHTML = h;

      var av = document.getElementById('id-card-avatar');
      if (av) av.addEventListener('click', function() {
        cb('OpenFileDialog', '选择头像图片', '*.png;*.jpg;*.jpeg;*.webp').then(cropAvatar);
      });
    }

    function renderPeerCard(sess) {
      // Peer node identity: show what we know about the remote peer
      var name = sess.nodeName || sess.stewardName || sess.topic || '远程节点';
      var letter = (sess.stewardName || sess.topic || 'S')[0].toUpperCase();
      var peerDID = sess.id; // session ID is the peer DID
      var didShort = peerDID.length > 6 ? '...' + peerDID.slice(-6) : peerDID;
      var online = sess.online;
      var connText = online ? '在线 · 加密信道已建立' : '离线 · 无活动连接';
      var level = sess.trustLevel || 0;

      var h = '';
      h += '<div style="display:flex;align-items:center;gap:14px">';
      h += '<div style="width:56px;height:56px;border-radius:50%;background:var(--org);display:flex;align-items:center;justify-content:center;flex-shrink:0">';
      h += '<span style="color:#fff;font-size:22px;font-weight:700">' + letter + '</span></div>';
      h += '<div style="flex:1;min-width:0">';
      h += '<div style="font-weight:600;font-size:14px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' + esc(name) + '</div>';
      h += '<div style="font-size:11px;color:' + (online ? 'var(--grn)' : 'var(--text-hint)') + '">' + connText + '</div>';
      h += '</div></div>';

      h += '<div style="background:var(--bg);border-radius:8px;padding:10px">';
      h += '<div style="display:flex;justify-content:space-between;margin-bottom:4px"><span style="font-size:11px;color:var(--text-hint)">信任等级</span><span style="font-weight:700;color:var(--org)">LV ' + level + '</span></div>';
      h += '<div style="margin-top:2px;font-size:10px;color:var(--text-hint);text-align:right">' + (online ? '已建立 Noise 加密信道' : '未建立连接') + '</div>';
      h += '</div>';

      h += '<div style="font-size:10px;color:var(--text-hint);word-break:break-all">Sovexis DID: <span style="color:var(--text);font-family:monospace">' + esc(didShort) + '</span></div>';

      card.innerHTML = h;
    }

    function openCard(targetId) {
      currentCardTarget = targetId;
      if (targetId === 'local') {
        renderLocalCard();
      } else {
        var sess = state.sessions.find(function(s) { return s.id === targetId; });
        if (sess) { renderPeerCard(sess); } else { renderLocalCard(); }
      }
      card.style.display = 'flex';
    }

    function cropAvatar(path) {
      if (!path) return;
      var img = new Image();
      img.onload = function() {
        var size = Math.min(img.naturalWidth, img.naturalHeight, 256);
        var canvas = document.createElement('canvas');
        canvas.width = size; canvas.height = size;
        var ctx = canvas.getContext('2d');
        ctx.beginPath();
        ctx.arc(size/2, size/2, size/2, 0, Math.PI*2);
        ctx.clip();
        var sx = Math.max(0, (img.naturalWidth - size) / 2);
        var sy = Math.max(0, (img.naturalHeight - size) / 2);
        ctx.drawImage(img, sx, sy, size, size, 0, 0, size, size);
        avatarImg = canvas.toDataURL('image/png');
        var logoEl = document.getElementById('sb-logo');
        if (logoEl) {
          logoEl.style.background = 'url(' + avatarImg + ') center/cover';
          var span = logoEl.querySelector('span');
          if (span) span.style.display = 'none';
        }
        renderLocalCard();
      };
      img.src = 'file:///' + path.replace(/\\/g, '/');
    }

    // Logo click → open local identity card (toggle)
    logo.addEventListener('click', function(e) {
      e.stopPropagation();
      if (card.style.display === 'flex' && currentCardTarget === 'local') {
        card.style.display = 'none'; return;
      }
      openCard('local');
    });

    // Session avatar click → open peer identity card
    window._openPeerIdentity = function(sessionId) {
      if (card.style.display === 'flex' && currentCardTarget === sessionId) {
        card.style.display = 'none'; return;
      }
      openCard(sessionId);
    };

    // Close card on outside click
    document.addEventListener('click', function(e) {
      if (card.style.display === 'flex' && !card.contains(e.target) && e.target !== logo && !logo.contains(e.target)) {
        card.style.display = 'none';
      }
    });
  }

  /* ═══════════════ INIT ═══════════════ */
  var proactiveTimer = null;

  async function init() {
    initModals();
    initSidebar();
    initThemeToggle();
    initDropdown();
    initChat();
    initAvatar();
    await initSessionList();
    await refreshModelList();
    selectSession('local');
    proactiveGreet();

    // Listen for Wails model-status events
    if (window.go && window.go.main && window.go.main.App) {
      try {
        window.runtime.EventsOn('model-status', function(data) {
          if (data && data.loaded !== undefined) {
            var sess = state.sessions.find(function(s) { return s.id === 'local' });
            if (sess) {
              sess.modelLoaded = data.loaded;
              sess.modelName = data.name || '';
              updateSendButton();
            }
          }
        });
      } catch(_) {}
    }

    // Listen for Wails status events (binding, node changes, etc.)
    try {
      window.runtime.EventsOn('status', function(data) {
        if (!data) return;
        state.dashboard = state.dashboard || {};
        Object.assign(state.dashboard, {status: data});
        // Refresh current page if network/node
        if (state.page === 'network') refreshNetworkIfVisible();
        else if (state.page === 'node') refreshNodeStatus();
        // Update sidebar logo letter if node name changed
        if (data.bindingStatus === 'bound' && data.boundDid) {
          var el = document.getElementById('sb-logo-letter');
          if (el && data.boundDid) el.textContent = data.boundDid.charAt(0).toUpperCase();
        }
      });
    } catch(_) {}

    // Listen for steward streaming tokens
    try {
      window.runtime.EventsOn('steward-token', function(data) {
        if (!data || !data.token) return;
        streamBuffer += data.token;
        if (streamTimer) clearTimeout(streamTimer);
        streamTimer = setTimeout(function() {
          if (streamEl) {
            appendTextToMsg(streamEl, streamBuffer);
            streamBuffer = '';
          }
          streamTimer = null;
        }, streamDebounceMs);
      });
    } catch(_) {}

    // Listen for steward-token-stream-end to flush remaining buffer
    try {
      window.runtime.EventsOn('steward-token-end', function() {
        if (streamTimer) {
          clearTimeout(streamTimer);
          streamTimer = null;
        }
        if (streamBuffer && streamEl) {
          appendTextToMsg(streamEl, streamBuffer);
          streamBuffer = '';
        }
        streamEl = null;
        saveSessionMessages(state.activeSessionId, state.chatMsgs);
        updateSendButton();
      });
    } catch(_) {}

    // Listen for steward-token-interrupted
    try {
      window.runtime.EventsOn('steward-token-interrupted', function() {
        if (streamTimer) {
          clearTimeout(streamTimer);
          streamTimer = null;
        }
        if (streamBuffer && streamEl) {
          appendTextToMsg(streamEl, streamBuffer);
          streamBuffer = '';
        }
        if (streamEl) {
          appendTextToMsg(streamEl, ' [流式中断]');
        }
        streamEl = null;
        saveSessionMessages(state.activeSessionId, state.chatMsgs);
        updateSendButton();
      });
    } catch(_) {}

    // Listen for steward confirmation requests
    try {
      window.runtime.EventsOn('steward-confirm', function(data) {
        if (!data) return;
        renderConfirmCard(data.toolName, data.reason);
      });
    } catch(_) {}

    // 30s polling: dashboard + P2P peers online status + model status
    proactiveTimer = setInterval(async function() {
      try {
        var d = await cb('GetDashboardData');
        if (d) state.dashboard = d;
        // Update P2P peer online status
        var peers = await cb('GetP2PPeers') || [];
        peers.forEach(function(p) {
          var k = p.address || p.id;
          if (!k) return;
          var sess = state.sessions.find(function(s) { return s.id === k; });
          if (sess) sess.online = p.connected || false;
        });
        var sess = state.sessions.find(function(s) { return s.id === state.activeSessionId; });
        if (sess && sess.isLocal) {
          await refreshModelList();
        }
        renderSessionList();
        // Refresh network/node page data in background
        if (state.page === 'network') refreshNetworkIfVisible();
        else if (state.page === 'node') refreshNodeStatus();
      } catch(_) {}
    }, 30000);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }

})();
