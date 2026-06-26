/* ══════════════════════════════════════════════
   settings.js — 设置独立页面模块
   ══════════════════════════════════════════════ */
(function(exports) {
  'use strict';
  var curSec = 'network', curSteward = null;

  exports.initSettings = function() {
    // Sidebar nav
    var navEl = document.querySelector('#settings-nav');
    if (navEl) {
      navEl.addEventListener('click', function(e) {
        var btn = e.target.closest('.settings-nav-item');
        if (!btn) return;
        exports.switchSettingsSection(btn.dataset.sec);
      });
    }
    // Backdrop / close
    var backdrop = document.querySelector('#modal-settings-backdrop');
    if (backdrop) backdrop.addEventListener('click', exports.closeSettings);
    var closeBtn = document.querySelector('#modal-settings [data-close]');
    if (closeBtn) closeBtn.addEventListener('click', exports.closeSettings);

    exports.switchSettingsSection('network');
  };

  exports.openSettings = function() {
    var el = document.getElementById('modal-settings');
    if (el) el.classList.add('show');
    exports.initSettings();
  };
  exports.closeSettings = function() {
    var el = document.getElementById('modal-settings');
    if (el) el.classList.remove('show');
  };

  exports.switchSettingsSection = async function(sec) {
    curSec = sec;
    document.querySelectorAll('.settings-nav-item').forEach(function(b) {
      b.classList.toggle('active', b.dataset.sec === sec);
    });
    var c = document.getElementById('settings-content');
    // Remove old steward sub-menu if any
    var oldSub = document.querySelector('.steward-sub');
    if (oldSub) oldSub.remove();
    if (sec === 'steward') {
      // Build steward sub-menu
      var nav = document.getElementById('settings-nav');
      if (!nav) return;
      var sub = document.createElement('div');
      sub.className = 'steward-sub';
      sub.id = 'steward-sub';
      var items = [
        {k:'skills',n:'技能管理'},
        {k:'memory',n:'记忆系统'},
        {k:'security',n:'安全规则'},
        {k:'perf',n:'性能调优'}
      ];
      items.forEach(function(it) {
        var el = document.createElement('button');
        el.className = 'steward-sub-item' + (curSteward === it.k ? ' active' : '');
        el.dataset.sk = it.k;
        el.textContent = it.n;
        el.addEventListener('click', function() {
          document.querySelectorAll('.steward-sub-item').forEach(function(x) { x.classList.remove('active'); });
          el.classList.add('active');
          curSteward = it.k;
          exports.renderStewardSection(it.k);
        });
        sub.appendChild(el);
      });
      nav.appendChild(sub);
      exports.renderStewardSection(curSteward || 'skills');
    } else if (sec === 'network') { c.innerHTML = await exports.renderNetwork(); exports.bindNetwork(); }
    else if (sec === 'storage') { c.innerHTML = await exports.renderStorage(); exports.bindStorage(); }
    else if (sec === 'node') { c.innerHTML = await exports.renderNode(); exports.bindNode(); }
  };

  /* ── Helper: slider row ── */
  function sliderRow(id, label, val, desc, min, max, step) {
    min = min || 0; max = max || 100; step = step || 1; val = val !== undefined ? val : 50;
    return '<div class="setting-row" style="flex-wrap:wrap">' +
      '<span class="setting-label">' + label + '</span>' +
      '<div style="display:flex;align-items:center;gap:8px">' +
      '<input type="range" id="' + id + '" min="' + min + '" max="' + max + '" step="' + step + '" value="' + val + '" style="width:160px">' +
      '<span class="slider-val" id="' + id + '-val">' + val + '</span>' +
      '</div>' +
      (desc ? '<div style="width:100%;font-size:11px;color:var(--text-hint);margin-top:2px;padding-left:0">' + desc + '</div>' : '') +
      '</div>';
  }

  /* ── Network ── */
  exports.renderNetwork = async function() {
    var cfg = await cb('GetSettings')||{};
    var h = '<div class="card"><div class="card-title">网络配置</div>';
    h += '<div class="setting-row"><span class="setting-label">服务端口号</span><input class="setting-input" id="stg-port" type="number" value="'+(cfg.port||8100)+'"></div>';
    h += '<div class="setting-row"><span class="setting-label">TLS 加密</span><button class="toggle'+(cfg.tls!==false?' on':'')+'" id="stg-tls"></button></div>';
    h += '<button class="btn btn-primary" id="stg-save-net" style="margin-top:10px">保存网络设置</button></div>';
    return h;
  };
  exports.bindNetwork = function() {
    var tlsEl = document.getElementById('stg-tls');
    if (tlsEl) tlsEl.addEventListener('click', function() { this.classList.toggle('on'); });
    var saveBtn = document.getElementById('stg-save-net');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var oldPort = (await cb('GetSettings')||{}).port||8100;
      var newPort = parseInt(document.getElementById('stg-port').value||8100);
      var tls = document.getElementById('stg-tls').classList.contains('on');
      if (!tls && (await cb('GetSettings')||{}).tls !== false) {
        if (!confirm('关闭TLS后，公网通信将不再安全。你的流量可能被窃听，连接可能被中间人攻击。仅建议在局域网调试时临时关闭。确定要关闭吗？')) return;
      }
      await cb('SaveSettings', {port:newPort, tls:tls});
      if (newPort !== oldPort) alert('端口修改后需重启节点生效');
      else alert('网络设置已保存');
    });
  };

  /* ── Storage ── */
  exports.renderStorage = async function() {
    var ss = await cb('GetStorageSettings')||{};
    var cfg = await cb('GetSettings')||{};
    var maxGB = ss.maxStorageGB || cfg.maxStorageGB || 100;
    var h = '<div class="card"><div class="card-title">存储配置</div>';
    h += '<div class="setting-row"><span class="setting-label">个人存储分配（GB）</span><div style="display:flex;align-items:center;gap:8px">';
    h += '<input type="range" id="stg-storage-slider" min="10" max="500" value="'+maxGB+'" style="width:200px">';
    h += '<input class="setting-input" id="stg-storage-val" type="number" value="'+maxGB+'" style="width:70px"></div></div>';
    var isProvider = (cfg.nodeType === 'provider');
    h += '<div class="setting-row"><span class="setting-label">商用存储分配（GB）</span>';
    if (isProvider) {
      h += '<div style="display:flex;align-items:center;gap:8px"><input type="range" id="stg-commercial-slider" min="10" max="500" value="'+(ss.commercialGB||0)+'" style="width:200px"><input class="setting-input" id="stg-commercial-val" type="number" value="'+(ss.commercialGB||0)+'" style="width:70px"></div>';
    } else {
      h += '<span class="text-muted">切换为服务商节点后可配置</span>';
    }
    h += '</div>';
    var home = (await cb('GetSettings')||{}).dataDir || 'C:\\.sovexis-node';
    h += '<div class="setting-row"><span class="setting-label">合约数据存储位置</span><button class="btn btn-small" id="stg-dir-contracts">'+(ss.contractsDir||home+'\\contracts')+'</button></div>';
    h += '<div class="setting-row"><span class="setting-label">管家数据存储位置</span><button class="btn btn-small" id="stg-dir-steward">'+(ss.stewardDir||home+'\\steward')+'</button></div>';
    h += '<div class="setting-row"><span class="setting-label">我的数据存储位置</span><button class="btn btn-small" id="stg-dir-my">'+(ss.myDataDir||home+'\\my-data')+'</button></div>';
    h += '<button class="btn btn-primary" id="stg-save-storage" style="margin-top:10px">保存存储设置</button></div>';
    return h;
  };
  exports.bindStorage = function() {
    var slider = document.getElementById('stg-storage-slider'), val = document.getElementById('stg-storage-val');
    if (slider && val) { slider.addEventListener('input', function() { val.value = slider.value; }); val.addEventListener('input', function() { slider.value = val.value; }); }
    var cs = document.getElementById('stg-commercial-slider'), cv = document.getElementById('stg-commercial-val');
    if (cs && cv) { cs.addEventListener('input', function() { cv.value = cs.value; }); cv.addEventListener('input', function() { cs.value = cv.value; }); }
    ['contracts','steward','my'].forEach(function(cat) {
      var btn = document.getElementById('stg-dir-'+cat);
      if (btn) btn.addEventListener('click', async function() {
        var dir = await cb('OpenFolderDialog', '选择存储目录');
        if (dir) { btn.textContent = dir; btn.dataset.dir = dir; }
      });
    });
    var saveBtn = document.getElementById('stg-save-storage');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var max = parseInt(document.getElementById('stg-storage-val').value||100);
      var data = {maxStorageGB:max};
      var dirContracts = document.getElementById('stg-dir-contracts');
      if (dirContracts && dirContracts.dataset.dir) data.contractsDir = dirContracts.dataset.dir;
      var dirSteward = document.getElementById('stg-dir-steward');
      if (dirSteward && dirSteward.dataset.dir) data.stewardDir = dirSteward.dataset.dir;
      var dirMy = document.getElementById('stg-dir-my');
      if (dirMy && dirMy.dataset.dir) data.myDataDir = dirMy.dataset.dir;
      await cb('SaveStorageSettings', data);
      await cb('SaveMaxStorage', max);
      alert('存储设置已保存');
    });
  };

  /* ── Node ── */
  exports.renderNode = async function() {
    var cfg = await cb('GetSettings')||{};
    var h = '<div class="card"><div class="card-title">节点配置</div>';
    h += '<div class="setting-row"><span class="setting-label">节点名称</span><input class="setting-input" id="stg-node-name" value="'+(cfg.nodeName||'')+'" style="width:180px"></div>';
    h += '<div class="setting-row"><span class="setting-label">节点类型</span><select class="setting-select" id="stg-node-type"><option value="personal" selected>个人节点</option><option value="provider" disabled>服务商（即将开放）</option></select></div>';
    h += '<button class="btn btn-primary" id="stg-save-node" style="margin-top:10px">保存节点设置</button></div>';
    return h;
  };
  exports.bindNode = function() {
    var saveBtn = document.getElementById('stg-save-node');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var name = document.getElementById('stg-node-name').value||'';
      await cb('SaveSettings', {nodeName:name});
      var el = document.getElementById('sb-logo-letter');
      if (el) el.textContent = (name||'S')[0].toUpperCase();
      alert('节点设置已保存');
    });
  };

  /* ══════════════════════════════════════════════
     Steward section routing
     ══════════════════════════════════════════════ */
  exports.renderStewardSection = function(k) {
    var c = document.getElementById('settings-content');
    if (!c) return;
    if (k === 'skills') { renderSkillManagement(c); }
    else if (k === 'memory') { renderMemorySystem(c); }
    else if (k === 'security') { renderSecurityRules(c); }
    else if (k === 'perf') { renderPerfTuning(c); }
  };

  /* ══════════════════════════════════════════════
     1. Skill Management
     ══════════════════════════════════════════════ */
  function renderSkillManagement(c) {
    var h = '<div class="card"><div class="card-title">内置工具</div>';
    h += '<div class="text-muted" style="margin-bottom:8px">管家内置工具列表，显示风险和来源标识</div>';
    h += '<div id="skills-builtin-list"><span class="text-muted">加载中...</span></div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title">MCP 技能安装</div>';
    h += '<div class="text-muted" style="margin-bottom:8px">从 URL 或本地文件安装 MCP 技能</div>';
    h += '<div class="setting-row"><span class="setting-label">URL 安装</span>';
    h += '<input class="setting-input" id="skills-mcp-url" placeholder="https://..." style="flex:1;margin-right:8px">';
    h += '<button class="btn btn-small btn-primary" id="btn-install-url">安装</button></div>';
    h += '<div class="setting-row"><span class="setting-label">文件安装</span>';
    h += '<button class="btn btn-small" id="btn-install-file">选择 .svxskill 文件</button></div>';
    h += '</div>';

    c.innerHTML = h;
    bindSkillManagement();
  }

  function bindSkillManagement() {
    // Load built-in tools list
    (async function() {
      var tools = await cb('GetSkillList') || [];
      var listEl = document.getElementById('skills-builtin-list');
      if (!listEl) return;
      if (tools.length === 0) { listEl.innerHTML = '<span class="text-muted">暂无内置工具</span>'; return; }
      var html = '';
      tools.forEach(function(t) {
        var riskBadge = '';
        var riskColor = '#4caf50';
        if (t.permission_level === 'require_confirmation') { riskBadge = '需确认'; riskColor = '#ff9800'; }
        else if (t.permission_level === 'forbidden') { riskBadge = '高风险'; riskColor = '#f44336'; }
        else { riskBadge = '安全'; }
        var sourceBadge = (t.execTarget || 'BUILTIN');
        html += '<div class="setting-row" style="align-items:center">';
        html += '<div style="flex:1"><span style="font-weight:600">' + esc(t.display_name || t.name) + '</span>';
        html += '<span class="badge" style="background:' + riskColor + ';color:#fff;margin-left:6px;font-size:10px;padding:1px 6px;border-radius:3px">' + esc(riskBadge) + '</span>';
        html += '<span class="badge badge-system" style="margin-left:4px">' + esc(sourceBadge) + '</span>';
        html += '<br><span class="text-muted" style="font-size:11px">' + esc(t.description || '') + '</span></div></div>';
      });
      listEl.innerHTML = html;
    })();

    var urlBtn = document.getElementById('btn-install-url');
    if (urlBtn) urlBtn.addEventListener('click', async function() {
      var urlInput = document.getElementById('skills-mcp-url');
      var url = (urlInput?.value || '').trim();
      if (!url) { alert('请输入有效的 URL'); return; }
      var r = await cb('InstallSkillByURL', url);
      alert(r && r.message ? r.message : '安装请求已提交');
    });

    var fileBtn = document.getElementById('btn-install-file');
    if (fileBtn) fileBtn.addEventListener('click', async function() {
      var file = await cb('OpenFileDialog', '选择 MCP 技能文件', '*.svxskill;*.zip');
      if (file) {
        var r = await cb('InstallSkillByFile', file);
        alert(r && r.message ? r.message : '安装请求已提交');
      }
    });
  }

  /* ══════════════════════════════════════════════
     3. Memory System
     ══════════════════════════════════════════════ */
  function renderMemorySystem(c) {
    var h = '';

    // 管家AI蓝图 §5.1：嵌入模型是记忆系统的强制依赖
    h += '<div class="card" style="border:1px solid var(--warning);background:var(--warning-light)">';
    h += '<div class="card-title" style="color:var(--warning-dark)">⚠ 嵌入模型是记忆系统的强制依赖</div>';
    h += '<div class="card-sub" style="font-size:11px">嵌入模型是记忆系统的强制依赖。未加载嵌入模型时，记忆系统不启动，管家将直接告知用户无法使用记忆功能。以下两个模型为内置模型，无需额外下载。</div>';
    h += '<div class="setting-row" style="margin-top:8px"><span class="setting-label">嵌入模型</span>';
    h += '<select class="setting-select" id="mem-embed-model"><option value="">未加载</option><option value="bge-small-zh">BGE-small-zh · 内置</option><option value="all-MiniLM-L6-v2">all-MiniLM-L6-v2 · 内置</option><option value="custom">自定义模型</option></select></div>';
    h += '<div class="text-muted" style="font-size:10px;margin-top:6px;color:var(--text-hint)">推荐使用 nomic-embed-text。请通过 Ollama (<code>ollama pull nomic-embed-text</code>) 或手动下载后放入模型目录。切换嵌入模型将清空所有记忆向量。</div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title">存储配额</div>';
    h += '<div class="setting-row"><span class="setting-label">配额大小 (GB)</span>';
    h += '<div style="display:flex;align-items:center;gap:8px">';
    h += '<input type="range" id="mem-quota-slider" min="1" max="500" value="100" style="width:200px">';
    h += '<input class="setting-input" id="mem-quota-val" type="number" value="100" style="width:70px" min="1" max="500"></div></div>';
    h += '<div class="setting-row"><span class="setting-label">手动管理</span>';
    h += '<button class="btn btn-small" id="mem-rebuild">重建索引</button>';
    h += '<button class="btn btn-small btn-danger" id="mem-clear" style="margin-left:8px">清除记忆</button></div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title">主动澄清</div>';
    h += '<div class="setting-row"><span class="setting-label">自动追问</span>';
    h += '<button class="toggle on" id="mem-auto-question"></button></div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title">导入/导出</div>';
    h += '<div class="setting-row" style="gap:8px">';
    h += '<button class="btn btn-primary" id="mem-export">导出记忆 (.svxmem)</button>';
    h += '<button class="btn btn-small" id="mem-import">导入记忆 (.svxmem)</button></div>';
    h += '</div>';

    c.innerHTML = h;
    bindMemorySystem();
  }

  function bindMemorySystem() {
    var qs = document.getElementById('mem-quota-slider'), qv = document.getElementById('mem-quota-val');
    if (qs && qv) {
      qs.addEventListener('input', function() { qv.value = qs.value; });
      qv.addEventListener('input', function() { qs.value = qv.value; });
    }

    var autoQ = document.getElementById('mem-auto-question');
    if (autoQ) autoQ.addEventListener('click', function() {
      this.classList.toggle('on');
      cb('SaveSceneQuestioning', this.classList.contains('on'));
    });

    var rebuildBtn = document.getElementById('mem-rebuild');
    if (rebuildBtn) rebuildBtn.addEventListener('click', async function() {
      if (!confirm('重建索引将清除现有向量索引并重新构建。确定继续？')) return;
      await cb('RebuildMemoryIndex');
      alert('索引重建任务已启动');
    });

    var clearBtn = document.getElementById('mem-clear');
    if (clearBtn) clearBtn.addEventListener('click', async function() {
      if (!confirm('确定要清除所有记忆数据？此操作不可撤销。')) return;
      await cb('ResetLearning');
      alert('已清除');
    });

    var exportBtn = document.getElementById('mem-export');
    if (exportBtn) exportBtn.addEventListener('click', async function() {
      var pwd = prompt('请输入导出密码（用于加密记忆包）：');
      if (!pwd) return;
      var r = await cb('ExportMemories', pwd);
      if (r && r.ok) alert('记忆已导出到：' + r.path + ' (' + (r.size || 0) + ' 字节)');
      else alert('导出失败：' + ((r && r.error) || '未知错误'));
    });

    var importBtn = document.getElementById('mem-import');
    if (importBtn) importBtn.addEventListener('click', async function() {
      var file = await cb('OpenFileDialog', '选择记忆文件', '*.svxmem');
      if (!file) return;
      var pwd = prompt('请输入导出时的密码：');
      if (!pwd) return;
      var r = await cb('ImportMemories', file, pwd);
      if (r && r.ok) alert('导入成功，共 ' + (r.count || 0) + ' 条记忆');
      else alert('导入失败：' + ((r && r.error) || '未知错误'));
    });

    // Load current config
    (async function() {
      var memCfg = await cb('GetMemoryConfig') || {};
      var qsEl = document.getElementById('mem-quota-slider');
      var qvEl = document.getElementById('mem-quota-val');
      if (qsEl && qvEl && memCfg.storage_quota_gb) {
        qsEl.value = memCfg.storage_quota_gb;
        qvEl.value = memCfg.storage_quota_gb;
      }
      var autoQEl = document.getElementById('mem-auto-question');
      if (autoQEl && memCfg.auto_ask_enabled !== undefined) {
        if (memCfg.auto_ask_enabled) autoQEl.classList.add('on');
        else autoQEl.classList.remove('on');
      }
    })();
  }

  /* ══════════════════════════════════════════════
     4. Security Rules
     ══════════════════════════════════════════════ */
  var CONST_RULES = [
    {id:'R01', title:'身份不可伪造', desc:'节点DID由ed25519密钥对唯一生成，任何第三方无法冒充节点身份。绑定关系经过Noise协议双向认证。'},
    {id:'R02', title:'数据主权归用户', desc:'所有个人数据加密存储于本地设备，上传至公共存储的数据需用户显式授权。用户可随时导出或删除全部数据。'},
    {id:'R03', title:'操作需可审计', desc:'所有节点操作记录于防篡改日志中。关键操作（支付、合约签署、绑定变更）需用户确认后方可执行。'},
    {id:'R04', title:'记忆不可越权', desc:'不同会话的记忆严格隔离。远程节点无法读取本地会话记忆。记忆导出需密码认证。'},
    {id:'R05', title:'通信端到端加密', desc:'节点间通信使用Noise IK握手协议建立端到端加密通道，前向安全性由临时密钥轮换保证。'},
    {id:'R06', title:'模型推理本地化', desc:'推理模型在本地运行，用户对话数据不离开设备。远程API调用仅在使用联网搜索时触发。'}
  ];

  function renderSecurityRules(c) {
    var h = '<div class="card"><div class="card-title">安全规则</div>';
    h += '<div class="text-muted" style="margin-bottom:12px">以下为管家遵守的 CONST 安全规则，所有操作均受这些规则约束。</div>';

    CONST_RULES.forEach(function(rule) {
      h += '<div class="setting-row" style="flex-direction:column;align-items:flex-start;padding:10px 12px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px">';
      h += '<div style="font-weight:600;font-size:13px;margin-bottom:4px">';
      h += '<span style="color:var(--grn);margin-right:6px">' + esc(rule.id) + '</span>';
      h += '<span>' + esc(rule.title) + '</span></div>';
      h += '<div style="font-size:12px;color:var(--text-hint);line-height:1.5">' + esc(rule.desc) + '</div></div>';
    });

    h += '</div>';
    c.innerHTML = h;
  }

  function esc(s) {
    if (!s) return '';
    return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
  }

  /* ══════════════════════════════════════════════
     5. Performance Tuning
     ══════════════════════════════════════════════ */
  var perfState = { expertOpen: false };

  async function renderPerfTuning(c) {
    var hw = await cb('GetHardwareInfo') || {};
    var mi = await cb('GetModelInfo') || {};
    var savedCfg = await cb('GetPerformanceConfig') || {};
    var vramTotal = hw.vramTotalMB || 0;
    var cpuCores = hw.cpuCores || 4;
    var isMoE = (mi.numExperts || 0) > 0;

    // Defaults
    var gpuLayers = savedCfg.gpuLayers || (vramTotal >= 24000 ? 40 : vramTotal >= 16000 ? 25 : vramTotal >= 8000 ? 15 : 5);
    var moeCpuOffload = savedCfg.moeCpuOffload || 20;
    var contextTokens = savedCfg.contextTokens || 32768;
    var flashAttn = savedCfg.flashAttention !== false;
    var kvQuant = savedCfg.kvCacheQuant || 'Q8_0';
    var keepInMem = savedCfg.keepInMemory || false;
    var perfPref = savedCfg.perfPreference || 'balanced';

    var h = '';

    // ── Model Card ──
    h += '<div class="card"><div class="card-title">模型</div>';
    h += '<div id="model-status-bar" style="margin-bottom:8px;display:none;align-items:center;gap:6px">';
    h += '<span class="spinner" style="width:14px;height:14px;border:2px solid var(--border);border-top-color:var(--primary);border-radius:50%;animation:spin 0.6s linear infinite;display:none" id="model-spinner"></span>';
    h += '<span id="model-status-text" style="font-size:11px"></span></div>';
    h += '<div class="setting-row"><span class="setting-label">已加载模型</span>';
    h += '<span id="perf-model-name" style="font-size:12px">' + (mi.name || '未加载') + '</span>' + (mi.parameters ? ' <span style="font-size:10px;color:var(--text-hint)">· ' + mi.parameters + '</span>' : '') + '</div>';
    h += '<div class="setting-row"><span class="setting-label"></span>';
    h += '<button class="btn btn-primary btn-small" id="perf-load-model" style="font-size:11px">加载模型</button>';
    h += '<button class="btn btn-small" id="perf-unload-model" style="font-size:11px;margin-left:4px">卸载</button></div>';
    if (mi.name) {
      h += '<div class="setting-row"><span class="setting-label">参数量</span><span>' + (mi.parameters || '--') + '</span></div>';
      h += '<div class="setting-row"><span class="setting-label">量化等级</span><span>' + (mi.quantization || 'FP16') + '</span></div>';
      h += '<div class="setting-row"><span class="setting-label">总层数</span><span>' + (mi.numLayers || '--') + '</span></div>';
      if (isMoE) { h += '<div class="setting-row"><span class="setting-label">MoE 专家数</span><span>' + mi.numExperts + '</span></div>'; }
      h += '<div class="setting-row"><span class="setting-label">原生上下文</span><span>' + (mi.contextLength || '--') + ' token</span></div>';
    }
    // Multimodal parts — alongside model since they're loaded together
    h += '<div class="setting-row" style="margin-top:8px"><span class="setting-label">多模态</span>';
    h += '<button class="toggle" id="perf-multimodal"></button>';
    h += '<button class="btn btn-small" id="perf-mmproj" style="margin-left:8px;font-size:10px">未选择 mmproj</button></div>';
    h += '</div>';

    // ── Performance Preference ──
    h += '<div class="card"><div class="card-title">性能偏好</div>';
    h += '<div class="setting-row">';
    h += '<div style="display:flex;align-items:center;gap:8px;width:100%">';
    h += '<span style="font-size:11px;color:var(--text-hint);width:60px;text-align:right">响应最快</span>';
    h += '<input type="range" id="perf-pref" min="0" max="2" step="1" value="' + (perfPref === 'fast' ? 0 : perfPref === 'saving' ? 2 : 1) + '" style="flex:1">';
    h += '<span style="font-size:11px;color:var(--text-hint);width:60px">最省资源</span>';
    h += '</div></div>';
    h += '<div id="perf-pref-label" style="text-align:center;font-size:12px;color:var(--text-hint);margin-top:4px"></div>';
    h += '</div>';

    // ── Context Memory ──
    h += '<div class="card"><div class="card-title">记忆容量</div>';
    h += '<div class="setting-row"><span class="setting-label">上下文长度 (token)</span>';
    h += '<input class="setting-input" id="perf-ctx" type="number" value="' + contextTokens + '" min="4096" max="262144" style="width:120px">';
    h += '<span style="font-size:10px;color:var(--text-hint);margin-left:4px">4096-262144</span></div>';
    h += '</div>';

    // ── Advanced Settings ──
    h += '<div class="collapse-panel' + (perfState.expertOpen ? ' open' : '') + '" id="panel-perf-expert">';
    h += '<div class="collapse-header" onclick="var p=document.getElementById(\'panel-perf-expert\');p.classList.toggle(\'open\');window._perfExpertToggled(p.classList.contains(\'open\'))">';
    h += '<div class="collapse-header-left">专家调优</div>';
    h += '<div class="collapse-header-right"><span class="collapse-triangle"></span></div>';
    h += '</div>';
    h += '<div class="collapse-body" style="padding:12px">';

    // Hardware scheduling — each param in its own card
    h += '<div class="card"><div class="card-title" style="font-size:12px">GPU 卸载层数</div>';
    h += '<div class="setting-row"><input class="setting-input" id="perf-gpu-layers" type="number" value="' + gpuLayers + '" min="0" max="999" style="width:80px">';
    h += '<span id="perf-gpu-warn" style="font-size:10px;color:var(--warning);margin-left:4px;display:none"></span></div>';
    h += '<div style="font-size:10px;color:var(--text-hint);margin-top:4px">将模型权重分配到 GPU 显存加速推理。显存越小，此值越低。</div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title" style="font-size:12px">CPU 线程池大小</div>';
    h += '<div class="setting-row"><input class="setting-input" id="perf-cpu-threads" type="number" value="' + (savedCfg.cpuThreads || cpuCores) + '" min="1" max="128" style="width:80px">';
    h += '<span style="font-size:10px;color:var(--text-hint);margin-left:8px">默认 ' + cpuCores + ' (物理核心)</span></div>';
    h += '<div style="font-size:10px;color:var(--text-hint);margin-top:4px">控制 CPU 并行解码线程数，过小会拖慢推理速度。</div>';
    h += '</div>';

    h += '<div class="card"><div class="card-title" style="font-size:12px">评估批处理大小</div>';
    h += '<div class="setting-row"><input class="setting-input" id="perf-batch" type="number" value="' + (savedCfg.batchSize || 1024) + '" min="64" max="65536" style="width:100px"></div>';
    h += '<div style="font-size:10px;color:var(--text-hint);margin-top:4px">预填充长上下文时的并行 token 数，越大长文本加载越快，但占用更多内存。</div>';
    h += '</div>';

    // MoE Expert Scheduling (only for MoE models)
    if (isMoE) {
      h += '<div class="card"><div class="card-title">MoE 专家调度</div>';
      h += '<div class="setting-row"><span class="setting-label">卸载到 CPU 的专家层数</span>';
      h += '<input class="setting-input" id="perf-moe-cpu" type="number" value="' + moeCpuOffload + '" min="0" max="' + (mi.numExperts || 60) + '" style="width:80px">';
      h += '<span id="perf-moe-warn" style="font-size:10px;color:var(--warning);margin-left:4px;display:none"></span></div>';
      h += '<div class="text-muted" style="font-size:10px;margin-top:2px">将部分专家路由逻辑交给 CPU 运算。显存充足可降低此值，更多专家放 GPU 提速。</div>';
      h += '<div class="setting-row"><span class="setting-label">专家数量</span><span>' + mi.numExperts + '</span><span style="font-size:10px;color:var(--text-hint);margin-left:4px">由模型架构决定，不可修改</span></div>';
      h += '</div>';
    }

    // Context & Memory
    h += '<div class="card"><div class="card-title">上下文与内存</div>';
    h += '<div class="setting-row"><span class="setting-label">快速注意力 Flash Attention</span>';
    h += '<button class="toggle' + (flashAttn ? ' on' : '') + '" id="perf-flash-attn"></button></div>';
    h += '<div class="text-muted" style="font-size:10px;margin-top:2px">优化注意力计算，降低显存占用、提升生成速度。推荐开启。</div>';

    h += '<div class="setting-row"><span class="setting-label">KV 缓存量化类型</span>';
    h += '<select class="setting-select" id="perf-kv-quant" style="width:100px">';
    h += '<option value="off">关闭</option>';
    h += '<option value="Q8_0"' + (kvQuant === 'Q8_0' ? ' selected' : '') + '>Q8_0</option>';
    h += '<option value="Q4_0"' + (kvQuant === 'Q4_0' ? ' selected' : '') + '>Q4_0</option>';
    h += '</select></div>';
    h += '<div class="text-muted" style="font-size:10px;margin-top:2px">把对话历史缓存从 FP16 压缩到 8 位，直接减少 40%+ 显存占用。显存紧张时推荐开启。</div>';

    h += '<div class="setting-row"><span class="setting-label">保持模型在内存中</span>';
    h += '<button class="toggle' + (keepInMem ? ' on' : '') + '" id="perf-keep-mem"></button></div>';
    h += '<div class="text-muted" style="font-size:10px;margin-top:2px">加载完成后不释放权重，切换对话无需重复加载。内存充足时可开启。</div>';
    h += '</div>';

    // Apply + Reset buttons
    h += '<div style="margin-top:12px;display:flex;gap:8px;align-items:center">';
    h += '<button class="btn btn-primary" id="perf-apply">应用</button>';
    h += '<button class="btn btn-small" id="perf-reset">恢复默认</button>';
    h += '<span id="perf-vram-est" style="font-size:11px;color:var(--text-hint);margin-left:8px"></span>';
    h += '</div>';

    h += '</div></div>'; // collapse-body + collapse-panel

    c.innerHTML = h;
    bindPerfTuning(isMoE, vramTotal, mi, savedCfg);
  }

  function bindPerfTuning(isMoE, vramTotal, mi, savedCfg) {
    var numLayers = mi.numLayers || 32;
    var maxCtx = mi.contextLength || 262144;

    // Model loading state machine via EventsOn
    window.runtime.EventsOn('model-status', function(data) {
      var bar = document.getElementById('model-status-bar');
      var spinner = document.getElementById('model-spinner');
      var text = document.getElementById('model-status-text');
      if (!bar || !text) return;
      bar.style.display = 'flex';
      if (data.status === 'starting') {
        if (spinner) spinner.style.display = 'inline-block';
        text.textContent = '正在选择模型文件…';
        text.style.color = 'var(--text-hint)';
      } else if (data.status === 'loading') {
        if (spinner) spinner.style.display = 'inline-block';
        text.textContent = '正在加载模型… (GPU: ' + (data.gpuLayers || '?') + '层, 上下文: ' + (data.ctxSize || '?') + ')';
        text.style.color = 'var(--text-hint)';
      } else if (data.status === 'loaded') {
        if (spinner) spinner.style.display = 'none';
        text.textContent = '✓ 加载成功 — ' + data.name + (data.quantization ? ' (' + data.quantization + ')' : '');
        text.style.color = 'var(--grn)';
        // Auto-refresh to show model details
        setTimeout(function() { renderPerfTuning(document.getElementById('settings-content')); }, 500);
        // Auto-hide status bar after 5s
        setTimeout(function() { bar.style.display = 'none'; }, 5000);
      } else if (data.status === 'error') {
        if (spinner) spinner.style.display = 'none';
        text.textContent = '✗ 加载失败: ' + (data.error || '未知错误');
        text.style.color = 'var(--danger)';
      } else if (data.status === 'cancelled') {
        if (spinner) spinner.style.display = 'none';
        text.textContent = '已取消';
        text.style.color = 'var(--text-hint)';
        setTimeout(function() { bar.style.display = 'none'; }, 2000);
      }
    });

    // Load model button
    var loadBtn = document.getElementById('perf-load-model');
    if (loadBtn) loadBtn.addEventListener('click', async function() {
      cb('LoadModelFile', '').then(function(r) {
        if (!r || !r.ok) { alert('加载失败: ' + ((r && r.error) || '未知错误')); }
      });
    });

    // Unload model button
    var unloadBtn = document.getElementById('perf-unload-model');
    if (unloadBtn) unloadBtn.addEventListener('click', async function() {
      if (!confirm('确定卸载模型？当前会话将被中断。')) return;
      cb('UnloadModel').then(function(r) {
        if (r && r.ok) { alert('模型已卸载'); renderPerfTuning(document.getElementById('settings-content')); }
        else { alert('卸载失败'); }
      });
    });

    function showVRAM() {
      var gpu = parseInt(document.getElementById('perf-gpu-layers')?.value || 0);
      var ctx = parseInt(document.getElementById('perf-ctx')?.value || 32768);
      var kv = document.getElementById('perf-kv-quant')?.value || 'Q8_0';
      var moeCpu = isMoE ? parseInt(document.getElementById('perf-moe-cpu')?.value || 20) : 20;
      cb('EstimateVRAM', {gpuLayers:gpu, contextTokens:ctx, kvCacheQuant:kv, moeCpuOffload:moeCpu}).then(function(r) {
        var el = document.getElementById('perf-vram-est');
        if (!el) return;
        if (r && r.totalVRAM) {
          var pct = vramTotal > 0 ? Math.round(r.totalVRAM / vramTotal * 100) : 0;
          var warn = document.getElementById('perf-gpu-warn');
          if (pct > 90 && warn) {
            warn.textContent = '⚠ 可能超出显存上限 (' + pct + '%)';
            warn.style.display = 'inline';
          } else if (warn) { warn.style.display = 'none'; }
          el.textContent = '预估显存占用: ' + r.totalVRAM + ' MB (' + pct + '%)';
        } else {
          el.textContent = '显存预估不可用';
        }
      });
    }

    // Performance preference slider
    var prefSlider = document.getElementById('perf-pref');
    var prefLabel = document.getElementById('perf-pref-label');
    if (prefSlider && prefLabel) {
      var labels = ['响应最快', '平衡', '最省资源'];
      prefLabel.textContent = labels[parseInt(prefSlider.value)];
      prefSlider.addEventListener('input', function() {
        var v = parseInt(this.value);
        prefLabel.textContent = labels[v];
        var gpuEl = document.getElementById('perf-gpu-layers');
        var kvEl = document.getElementById('perf-kv-quant');
        if (!gpuEl || !kvEl) return;
        // Auto-set according to perf preference table
        if (v === 0) { // 响应最快
          gpuEl.value = numLayers;
          if (kvEl) kvEl.value = 'off';
        } else if (v === 1) { // 平衡
          gpuEl.value = vramTotal >= 24000 ? 40 : vramTotal >= 16000 ? 25 : vramTotal >= 8000 ? 15 : 5;
          if (kvEl) kvEl.value = 'Q8_0';
        } else { // 最省资源
          gpuEl.value = 10;
          if (kvEl) kvEl.value = 'Q4_0';
        }
        showVRAM();
      });
    }

    // GPU layers + VRAM warn
    var gpuInput = document.getElementById('perf-gpu-layers');
    if (gpuInput) {
      gpuInput.addEventListener('input', function() {
        var v = parseInt(this.value);
        if (v > numLayers) { this.style.borderColor = 'var(--danger)'; } else { this.style.borderColor = ''; }
        showVRAM();
      });
    }

    // Context length validation
    var ctxInput = document.getElementById('perf-ctx');
    if (ctxInput) {
      ctxInput.addEventListener('input', function() {
        var v = parseInt(this.value);
        if (v < 4096 || v > maxCtx) { this.style.borderColor = 'var(--danger)'; } else { this.style.borderColor = ''; }
        showVRAM();
      });
    }

    // KV quant → VRAM update
    var kvSel = document.getElementById('perf-kv-quant');
    if (kvSel) kvSel.addEventListener('change', showVRAM);

    // MoE Expert input
    var moeInput = document.getElementById('perf-moe-cpu');
    if (moeInput) {
      moeInput.addEventListener('input', function() {
        var v = parseInt(this.value);
        var maxE = mi.numExperts || 60;
        var warn = document.getElementById('perf-moe-warn');
        if (v > maxE) { this.style.borderColor = 'var(--danger)'; if (warn) { warn.textContent = '⚠ 超出专家总数 ' + maxE; warn.style.display = 'inline'; } }
        else { this.style.borderColor = ''; if (warn) warn.style.display = 'none'; }
        showVRAM();
      });
    }

    // Apply button
    var applyBtn = document.getElementById('perf-apply');
    if (applyBtn) applyBtn.addEventListener('click', function() {
      var gpuVal = parseInt(document.getElementById('perf-gpu-layers')?.value || 0);
      var ctxVal = parseInt(document.getElementById('perf-ctx')?.value || 0);
      var batchVal = parseInt(document.getElementById('perf-batch')?.value || 1024);
      if (gpuVal > numLayers) { alert('GPU 卸载层数不能超过模型总层数 (' + numLayers + ')'); return; }
      if (ctxVal < 4096 || ctxVal > maxCtx) { alert('记忆容量必须在 4096-' + maxCtx + ' token 之间'); return; }
      var cfg = {
        gpuLayers: gpuVal,
        cpuThreads: parseInt(document.getElementById('perf-cpu-threads')?.value || 4),
        batchSize: batchVal,
        contextTokens: ctxVal,
        flashAttention: document.getElementById('perf-flash-attn')?.classList.contains('on') !== false,
        kvCacheQuant: document.getElementById('perf-kv-quant')?.value || 'Q8_0',
        keepInMemory: document.getElementById('perf-keep-mem')?.classList.contains('on') || false,
        perfPreference: ['fast','balanced','saving'][parseInt(document.getElementById('perf-pref')?.value || 1)],
        moeCpuOffload: isMoE ? parseInt(document.getElementById('perf-moe-cpu')?.value || 20) : 0
      };
      var lines = [];
      lines.push('GPU 卸载层数: ' + cfg.gpuLayers);
      lines.push('CPU 线程池: ' + cfg.cpuThreads);
      lines.push('上下文长度: ' + cfg.contextTokens);
      lines.push('KV 缓存量化: ' + cfg.kvCacheQuant);
      if (isMoE) lines.push('MoE CPU 卸载: ' + cfg.moeCpuOffload);
      if (!confirm('即将变更以下参数，应用后若模型已加载，变更将在下次加载模型时生效：\n\n' + lines.join('\n'))) return;
      cb('SavePerformanceConfig', cfg).then(function(r) {
        if (r === 'ok') alert('性能配置已保存'); else alert('保存失败: ' + r);
      });
    });

    // Reset button
    var resetBtn = document.getElementById('perf-reset');
    if (resetBtn) resetBtn.addEventListener('click', function() {
      if (!confirm('恢复所有参数为系统智能默认值？')) return;
      var def = {
        gpuLayers: vramTotal >= 24000 ? 40 : vramTotal >= 16000 ? 25 : vramTotal >= 8000 ? 15 : 5,
        cpuThreads: savedCfg.cpuThreads || 4,
        batchSize: 1024,
        contextTokens: 32768,
        flashAttention: true,
        kvCacheQuant: 'Q8_0',
        keepInMemory: false,
        perfPreference: 'balanced',
        moeCpuOffload: isMoE ? 20 : 0
      };
      cb('SavePerformanceConfig', def).then(function(r) {
        if (r === 'ok') { alert('已恢复默认'); renderPerfTuning(document.getElementById('settings-content')); }
        else alert('恢复失败');
      });
    });

    // Initial VRAM estimate
    setTimeout(showVRAM, 300);

    // Multimodal toggle + mmproj
    var mmToggle = document.getElementById('perf-multimodal');
    if (mmToggle) mmToggle.addEventListener('click', function() { this.classList.toggle('on'); });
    var mmprojBtn = document.getElementById('perf-mmproj');
    if (mmprojBtn) mmprojBtn.addEventListener('click', async function() {
      var path = await cb('OpenFileDialog', '选择 mmproj 文件', '*.gguf;*.bin');
      if (path) { mmprojBtn.textContent = path.split('\\').pop(); }
    });
  }

  window._perfExpertToggled = function(open) {
    perfState.expertOpen = open;
  };

  /* ══════════════════════════════════════════════
     Make steward render fns accessible for flyout
     ══════════════════════════════════════════════ */
  exports.renderSkillManagement = renderSkillManagement;
  exports.renderMemorySystem = renderMemorySystem;
  exports.renderSecurityRules = renderSecurityRules;

})(window.Settings = {});

// bridge helper
function cb(m, ...a) { return (window.go?.main?.App?.[m]?.(...a)) ?? Promise.resolve(null); }
