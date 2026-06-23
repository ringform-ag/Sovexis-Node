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
        {k:'personality',n:'人格'},
        {k:'language',n:'语言'},
        {k:'learning',n:'学习与记忆'},
        {k:'agent',n:'Agent设置'},
        {k:'model',n:'模型'},
        {k:'history',n:'历史版本'}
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
      exports.renderStewardSection(curSteward || 'personality');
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
    if (k === 'personality') { c.innerHTML = renderPersonality(); bindPersonality(); }
    else if (k === 'language') { c.innerHTML = renderLanguage(); bindLanguage(); }
    else if (k === 'learning') { renderLearning(c); }
    else if (k === 'agent') { renderAgentSettings(c); }
    else if (k === 'model') { renderModelStg(c); }
    else if (k === 'history') { renderStewardHistory(c); }
    else if (k === 'about') { renderStewardAbout(c); }
  };

  /* ══════════════════════════════════════════════
     1. Personality
     ══════════════════════════════════════════════ */
  function renderPersonality() {
    /* ── Core principles: edit/save toggle ── */
    var h = '<div class="card">';
    h += '<div class="card-title" style="display:flex;justify-content:space-between;align-items:center">';
    h += '<span>核心原则</span>';
    h += '<button class="btn btn-small btn-toggle-collapse" id="btn-toggle-principles" data-target="principles-body">编辑</button>';
    h += '</div>';
    h += '<div id="principles-body" style="display:none;margin-top:8px">';
    h += '<textarea class="setting-input" id="stg-principles" placeholder="管家底线原则内容" style="width:100%;height:120px;resize:vertical"></textarea>';
    h += '</div></div>';

    /* ── Personality Narrative: edit/save toggle ── */
    h += '<div class="card">';
    h += '<div class="card-title" style="display:flex;justify-content:space-between;align-items:center">';
    h += '<span>人设叙事</span>';
    h += '<button class="btn btn-small btn-toggle-collapse" id="btn-toggle-narrative" data-target="narrative-body">编辑</button>';
    h += '</div>';
    h += '<div id="narrative-body" style="display:none;margin-top:8px">';
    h += '<textarea class="setting-input" id="stg-narrative" placeholder="你的故事" style="width:100%;height:200px;resize:vertical"></textarea>';
    h += '</div></div>';

    /* ── 7 sliders ── */
    h += '<div class="card"><div class="card-title">性格参数</div>';
    h += sliderRow('stg-replyStyle', '回复风格', 50, '偏向简洁还是详细回复');
    h += sliderRow('stg-emotionTemp', '情感温度', 50, '回复中情感的强烈程度');
    h += sliderRow('stg-humorFreq', '幽默频率', 30, '在回复中使用幽默的频率');
    h += sliderRow('stg-emojiUsage', '表情使用', 40, '回复中使用emoji或表情的频率');
    h += sliderRow('stg-proactivity', '主动性', 60, '主动发起对话或提醒的倾向');
    h += sliderRow('stg-thinkDepth', '思考深度', 70, '分析问题时的深入程度');
    h += sliderRow('stg-compliance', '迎合度', 50, '回应用户偏好 vs 坚持己见的倾向');
    h += '</div>';

    /* ── Save ── */
    h += '<div style="margin-top:10px"><button class="btn btn-primary" id="btn-save-personality">保存人格配置</button></div>';
    return h;
  }

  /* ── Language standalone ── */
  function renderLanguage() {
    var h = '<div class="card"><div class="card-title">语言与称呼</div>';
    h += '<div class="setting-row"><span class="setting-label">主语言</span><select class="setting-select" id="stg-primaryLang"><option value="zh" selected>中文</option><option value="en">English</option><option value="ja">日本語</option><option value="ko">한국어</option></select></div>';
    h += '<div class="setting-row"><span class="setting-label">副语言</span><select class="setting-select" id="stg-secondaryLang"><option value="" selected>无</option><option value="zh">中文</option><option value="en">English</option><option value="ja">日本語</option><option value="ko">한국어</option></select></div>';
    h += '<div class="setting-row"><span class="setting-label">特殊语言</span><input class="setting-input" id="stg-specialLang" placeholder="例如：粤语、文言文"></div>';
    h += '<div class="setting-row"><span class="setting-label">用户称呼</span><input class="setting-input" id="stg-userAddress" placeholder="你希望管家如何称呼你"></div>';
    h += '<div class="setting-row"><span class="setting-label">管家自称</span><input class="setting-input" id="stg-stewardAddress" placeholder="管家对自己的称呼"></div>';
    h += '</div>';
    h += '<div style="margin-top:10px"><button class="btn btn-primary" id="btn-save-language">保存语言设置</button></div>';
    return h;
  }
  function bindLanguage() {
    (async function() {
      var cfg = await cb('GetStewardConfig')||{};
      if (cfg.primaryLang) { var p = document.getElementById('stg-primaryLang'); if (p) p.value = cfg.primaryLang; }
      if (cfg.secondaryLang) { var s = document.getElementById('stg-secondaryLang'); if (s) s.value = cfg.secondaryLang; }
      if (cfg.specialLang) { var sp = document.getElementById('stg-specialLang'); if (sp) sp.value = cfg.specialLang; }
      if (cfg.userAddress) { var u = document.getElementById('stg-userAddress'); if (u) u.value = cfg.userAddress; }
      if (cfg.stewardAddress) { var st = document.getElementById('stg-stewardAddress'); if (st) st.value = cfg.stewardAddress; }
    })();
    var saveBtn = document.getElementById('btn-save-language');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var data = {};
      data.primaryLang = document.getElementById('stg-primaryLang').value;
      data.secondaryLang = document.getElementById('stg-secondaryLang').value;
      data.specialLang = document.getElementById('stg-specialLang').value;
      data.userAddress = document.getElementById('stg-userAddress').value;
      data.stewardAddress = document.getElementById('stg-stewardAddress').value;
      var r = await cb('SavePersonalityConfig', data);
      alert(r === 'ok' ? '语言设置已保存' : r);
    });
  }

  function bindPersonality() {
    /* edit/save toggle for principles + narrative */
    function bindEditSave(btnId, bodyId, textareaId) {
      var toggleBtn = document.getElementById(btnId);
      var body = document.getElementById(bodyId);
      if (!toggleBtn || !body) return;
      toggleBtn.addEventListener('click', function() {
        var expanded = body.style.display !== 'none';
        if (expanded) {
          // Save mode: collapse and persist
          body.style.display = 'none';
          toggleBtn.textContent = '编辑';
          var ta = document.getElementById(textareaId);
          if (ta) {
            var data = {}; data[textareaId === 'stg-principles' ? 'principles' : 'narrative'] = ta.value;
            cb('SavePersonalityConfig', data);
          }
        } else {
          // Edit mode: expand
          body.style.display = 'block';
          toggleBtn.textContent = '保存';
        }
      });
    }
    bindEditSave('btn-toggle-principles', 'principles-body', 'stg-principles');
    bindEditSave('btn-toggle-narrative', 'narrative-body', 'stg-narrative');
    /* Slider value sync */
    ['stg-replyStyle','stg-emotionTemp','stg-humorFreq','stg-emojiUsage','stg-proactivity','stg-thinkDepth','stg-compliance'].forEach(function(id) {
      var s = document.getElementById(id), v = document.getElementById(id+'-val');
      if (s && v) s.addEventListener('input', function() { v.textContent = s.value; });
    });
    /* Load existing config */
    (async function() {
      var cfg = await cb('GetStewardConfig')||{};
      var principles = document.getElementById('stg-principles');
      if (principles && cfg.principles) principles.value = cfg.principles;
      var narrative = document.getElementById('stg-narrative');
      if (narrative && cfg.narrative) narrative.value = cfg.narrative;
      var replyStyle = document.getElementById('stg-replyStyle');
      if (replyStyle && cfg.replyStyle !== undefined) { replyStyle.value = cfg.replyStyle; var rv = document.getElementById('stg-replyStyle-val'); if (rv) rv.textContent = cfg.replyStyle; }
      var emotionTemp = document.getElementById('stg-emotionTemp');
      if (emotionTemp && cfg.emotionTemp !== undefined) { emotionTemp.value = cfg.emotionTemp; var ev = document.getElementById('stg-emotionTemp-val'); if (ev) ev.textContent = cfg.emotionTemp; }
      var humorFreq = document.getElementById('stg-humorFreq');
      if (humorFreq && cfg.humorFreq !== undefined) { humorFreq.value = cfg.humorFreq; var hv = document.getElementById('stg-humorFreq-val'); if (hv) hv.textContent = cfg.humorFreq; }
      var emojiUsage = document.getElementById('stg-emojiUsage');
      if (emojiUsage && cfg.emojiUsage !== undefined) { emojiUsage.value = cfg.emojiUsage; var uv = document.getElementById('stg-emojiUsage-val'); if (uv) uv.textContent = cfg.emojiUsage; }
      var proactivity = document.getElementById('stg-proactivity');
      if (proactivity && cfg.proactivity !== undefined) { proactivity.value = cfg.proactivity; var pv = document.getElementById('stg-proactivity-val'); if (pv) pv.textContent = cfg.proactivity; }
      var thinkDepth = document.getElementById('stg-thinkDepth');
      if (thinkDepth && cfg.thinkDepth !== undefined) { thinkDepth.value = cfg.thinkDepth; var tv = document.getElementById('stg-thinkDepth-val'); if (tv) tv.textContent = cfg.thinkDepth; }
      var compliance = document.getElementById('stg-compliance');
      if (compliance && cfg.compliance !== undefined) { compliance.value = cfg.compliance; var cv = document.getElementById('stg-compliance-val'); if (cv) cv.textContent = cfg.compliance; }
    })();
    /* Save */
    var saveBtn = document.getElementById('btn-save-personality');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var data = {
        principles: document.getElementById('stg-principles')?.value||'',
        narrative: document.getElementById('stg-narrative')?.value||'',
        replyStyle: parseInt(document.getElementById('stg-replyStyle')?.value||50),
        emotionTemp: parseInt(document.getElementById('stg-emotionTemp')?.value||50),
        humorFreq: parseInt(document.getElementById('stg-humorFreq')?.value||30),
        emojiUsage: parseInt(document.getElementById('stg-emojiUsage')?.value||40),
        proactivity: parseInt(document.getElementById('stg-proactivity')?.value||60),
        thinkDepth: parseInt(document.getElementById('stg-thinkDepth')?.value||70),
        compliance: parseInt(document.getElementById('stg-compliance')?.value||50)
      };
      await cb('SavePersonalityConfig', data);
      alert('人格配置已保存');
    });
  }

  /* ══════════════════════════════════════════════
     2. Tools & Skills
     ══════════════════════════════════════════════ */
  var BUILTIN_TOOLS = [
    {id:'file-manager', name:'文件管理', desc:'浏览与管理本地文件系统'},
    {id:'web-search', name:'网页搜索', desc:'搜索互联网信息'},
    {id:'code-exec', name:'代码执行', desc:'在沙箱中执行代码片段'},
    {id:'note-taker', name:'笔记工具', desc:'记录和检索笔记'},
    {id:'calendar', name:'日历管理', desc:'管理日程与提醒'},
    {id:'translator', name:'翻译工具', desc:'多语言实时翻译'}
  ];

  function renderToolsStg() {
    var h = '<div class="card">';
    h += '<div class="card-title" style="display:flex;justify-content:space-between;align-items:center">';
    h += '<span>工具与技能</span>';
    h += '<button class="btn btn-primary btn-small" id="btn-add-skill">+ 添加技能</button>';
    h += '</div>';

    BUILTIN_TOOLS.forEach(function(tool) {
      h += '<div class="setting-row" style="align-items:center">';
      h += '<div style="flex:1"><span>' + tool.name + '</span><span class="badge badge-system">系统内置</span><br><span class="text-muted" style="font-size:12px">' + tool.desc + '</span></div>';
      h += '<div style="display:flex;align-items:center;gap:8px">';
      h += '<button class="toggle on" id="toggle-' + tool.id + '"></button>';
      h += '<select class="setting-select" id="perm-' + tool.id + '" style="width:100px">';
      h += '<option value="always" selected>始终允许</option>';
      h += '<option value="ask">每次询问</option>';
      h += '<option value="never">禁止</option>';
      h += '</select>';
      h += '<button class="btn btn-small btn-danger" id="uninstall-' + tool.id + '" disabled>卸载</button>';
      h += '</div></div>';
    });
    h += '</div>';
    return h;
  }

  function bindToolsStg() {
    BUILTIN_TOOLS.forEach(function(tool) {
      var toggleEl = document.getElementById('toggle-' + tool.id);
      if (toggleEl) toggleEl.addEventListener('click', function() { this.classList.toggle('on'); });
    });
    var addBtn = document.getElementById('btn-add-skill');
    if (addBtn) addBtn.addEventListener('click', async function() {
      var file = await cb('OpenFileDialog', '选择技能文件', '*.svxskill;*.zip');
      if (file) {
        var ext = file.split('.').pop().toLowerCase();
        if (ext === 'svxskill' || ext === 'zip') {
          alert('技能包解析待后续版本支持');
        } else {
          alert('不支持的文件格式，请选择 .svxskill 或 .zip 文件');
        }
      }
    });
  }

  /* ══════════════════════════════════════════════
     3. Learning & Memory
     ══════════════════════════════════════════════ */

  var SCENE_CATEGORIES = [
    '通用对话','代码编程','数据分析','文档写作','创意设计','翻译校对',
    '数学推理','逻辑判断','阅读总结','知识问答','角色扮演','头脑风暴',
    '项目管理','日程规划','邮件处理','会议纪要','合同审查','法律咨询',
    '医疗健康','金融理财','教育学习','游戏娱乐','旅行规划','餐饮推荐',
    '家居生活','运动健身','心理疏导','社交建议','求职面试','演讲培训',
    '安全隐私','硬件操作','网络诊断','系统运维'
  ];

  async function renderLearning(c) {
    var stats = await cb('GetLearningStats')||{};
    var memCfg = await cb('GetMemoryConfig')||{};
    var embInfo = await cb('GetEmbeddingModel')||{};

    var h = '';

    /* ── Learning stats ── */
    h += '<div class="card"><div class="card-title">学习状态</div>';
    h += '<div class="setting-row"><span class="setting-label">距离指数</span><span>' + (stats.distanceScore||5000) + ' (' + (stats.distanceLevel||'普通') + ')</span></div>';
    h += '<div class="setting-row"><span class="setting-label">场景准确率</span><span>' + ((stats.sceneAccuracy||0)*100).toFixed(0) + '%</span></div>';
    h += '<div class="setting-row"><span class="setting-label">反馈统计</span><span>' + (stats.feedbackTotal||0) + ' 条 (' + (stats.feedbackPositive||0) + ' 正 / ' + (stats.feedbackNegative||0) + ' 负)</span></div>';
    h += '</div>';

    /* ── Scene auto-questioning ── */
    h += '<div class="card"><div class="card-title">自动追问</div>';
    h += '<div class="text-muted" style="margin-bottom:8px">管家在对话结束后自动追问场景分类，帮助提升记忆准确率。每小时最多追问一次。</div>';
    h += '<div class="setting-row"><span class="setting-label">自动追问开关</span>';
    h += '<button class="toggle on" id="lrn-auto-question"></button></div>';
    h += '</div>';

    /* ── Memory config ── */
    h += '<div class="card"><div class="card-title">记忆设置</div>';
    h += '<div class="setting-row"><span class="setting-label">空间分配 (GB)</span>';
    h += '<div style="display:flex;align-items:center;gap:8px"><input type="range" id="lrn-quota" min="1" max="500" value="' + (memCfg.storage_quota_gb||100) + '" style="width:160px"><span id="lrn-quota-val">' + (memCfg.storage_quota_gb||100) + '</span></div></div>';
    h += '<div class="setting-row"><span class="setting-label">检索范围</span><select class="setting-select" id="lrn-range"><option value="7d"' + (memCfg.retrieval_range==='7d'?' selected':'') + '>7天</option><option value="30d"' + (memCfg.retrieval_range!=='7d'&&memCfg.retrieval_range!=='90d'?' selected':'') + '>30天</option><option value="90d"' + (memCfg.retrieval_range==='90d'?' selected':'') + '>90天</option></select></div>';
    h += '<div class="setting-row"><span class="setting-label">检索深度</span>';
    h += '<div style="display:flex;align-items:center;gap:8px"><input type="range" id="lrn-retrieval-depth" min="1" max="10" value="' + (memCfg.retrieval_depth||5) + '" style="width:160px"><span id="lrn-retrieval-depth-val">' + (memCfg.retrieval_depth||5) + '</span></div></div>';
    /* Weight sliders */
    h += '<div class="card-sub" style="margin-top:8px">记忆权重</div>';
    h += sliderRow('lrn-w-short', '短期记忆权重', memCfg.weight_short||50);
    h += sliderRow('lrn-w-important', '重要记忆权重', memCfg.weight_important||80);
    h += sliderRow('lrn-w-history', '历史记忆权重', memCfg.weight_history||30);
    h += '</div>';

    /* ── Scene categories ── */
    h += '<div class="card"><div class="card-title">场景分类</div>';
    h += '<div style="display:grid;grid-template-columns:repeat(4,1fr);gap:4px;margin-top:8px">';
    var activeScenes = memCfg.activeScenes || [];
    SCENE_CATEGORIES.forEach(function(sc, i) {
      var checked = activeScenes.indexOf(sc) !== -1 || activeScenes.length === 0;
      h += '<label style="display:flex;align-items:center;gap:4px;font-size:13px;cursor:pointer;padding:2px 0">';
      h += '<input type="checkbox" class="lrn-scene-cb" value="' + sc + '"' + (checked?' checked':'') + '>';
      h += '<span>' + sc + '</span></label>';
    });
    h += '</div></div>';

    /* ── Embedding model ── */
    h += '<div class="card"><div class="card-title">嵌入模型</div>';
    h += '<div class="setting-row"><span class="setting-label">当前模型</span><span>' + (embInfo.modelName||'未配置') + '</span></div>';
    h += '<div style="display:flex;gap:8px;margin-top:8px">';
    h += '<button class="btn btn-small" id="lrn-switch-emb">切换模型</button>';
    h += '<button class="btn btn-small btn-warning" id="lrn-rebuild-index">重建索引</button>';
    h += '</div></div>';

    /* ── Data management ── */
    h += '<div class="card"><div class="card-title">数据管理</div>';
    h += '<div style="display:flex;gap:8px;flex-wrap:wrap">';
    h += '<button class="btn btn-small" id="lrn-compress">压缩数据</button>';
    h += '<button class="btn btn-small btn-danger" id="lrn-clear">清除所有记忆</button>';
    h += '<button class="btn btn-small btn-danger" id="lrn-reset">重置学习状态</button>';
    h += '</div></div>';

    /* ── Partner package ── */
    h += '<div class="card"><div class="card-title">伴侣包</div>';
    h += '<div style="display:flex;gap:8px">';
    h += '<button class="btn btn-primary" id="lrn-export-pkg">导出伴侣包</button>';
    h += '<button class="btn btn-small" id="lrn-import-pkg">导入伴侣包</button>';
    h += '</div></div>';

    c.innerHTML = h;
    bindLearning(memCfg);
  }

  function bindLearning(memCfg) {
    /* Quota slider */
    var qs = document.getElementById('lrn-quota'), qv = document.getElementById('lrn-quota-val');
    if (qs) qs.addEventListener('input', function() { if (qv) qv.textContent = qs.value; });
    /* Retrieval depth slider */
    var rds = document.getElementById('lrn-retrieval-depth'), rdv = document.getElementById('lrn-retrieval-depth-val');
    if (rds) rds.addEventListener('input', function() { if (rdv) rdv.textContent = rds.value; });
    /* Auto-questioning toggle */
    var qToggle = document.getElementById('lrn-auto-question');
    if (qToggle) qToggle.addEventListener('click', function() {
      this.classList.toggle('on');
      cb('SaveSceneQuestioning', this.classList.contains('on'));
    });
    /* Weight sliders */
    ['lrn-w-short','lrn-w-important','lrn-w-history'].forEach(function(id) {
      var s = document.getElementById(id), v = document.getElementById(id+'-val');
      if (s && v) s.addEventListener('input', function() { v.textContent = s.value; });
    });
    /* Save memory config */
    var saveMem = document.createElement('button');
    saveMem.className = 'btn btn-primary';
    saveMem.textContent = '保存记忆设置';
    saveMem.style.marginTop = '10px';
    saveMem.addEventListener('click', async function() {
      var scenes = [];
      document.querySelectorAll('.lrn-scene-cb:checked').forEach(function(cb) { scenes.push(cb.value); });
      var data = {
        storage_quota_gb: parseInt(document.getElementById('lrn-quota')?.value||100),
        retrieval_range: document.getElementById('lrn-range')?.value||'30d',
        retrieval_depth: parseInt(document.getElementById('lrn-retrieval-depth')?.value||5),
        weight_short: parseInt(document.getElementById('lrn-w-short')?.value||50),
        weight_important: parseInt(document.getElementById('lrn-w-important')?.value||80),
        weight_history: parseInt(document.getElementById('lrn-w-history')?.value||30),
        activeScenes: scenes
      };
      await cb('SaveMemoryConfig', data);
      alert('记忆设置已保存');
    });
    /* Find the last card and append save button */
    var cards = document.querySelectorAll('#settings-content .card');
    var lastCard = cards[cards.length - 1];
    if (lastCard) lastCard.appendChild(saveMem);

    /* Embedding buttons */
    var switchBtn = document.getElementById('lrn-switch-emb');
    if (switchBtn) switchBtn.addEventListener('click', async function() {
      var model = await cb('OpenFileDialog', '选择嵌入模型文件', '*.gguf;*.bin;*.pt;*.onnx');
      if (model) { await cb('SwitchEmbeddingModel', model); alert('嵌入模型已切换，正在重新索引...'); }
    });
    var rebuildBtn = document.getElementById('lrn-rebuild-index');
    if (rebuildBtn) rebuildBtn.addEventListener('click', async function() {
      if (!confirm('重建索引将清除现有向量索引并重新构建。确定继续？')) return;
      await cb('RebuildMemoryIndex');
      alert('索引重建任务已启动');
    });
    /* Data management */
    var compressBtn = document.getElementById('lrn-compress');
    if (compressBtn) {
      compressBtn.setAttribute('disabled', 'true');
      compressBtn.style.opacity = '0.5';
      compressBtn.style.cursor = 'not-allowed';
      compressBtn.textContent = '敬请期待';
      compressBtn.addEventListener('click', function(e) { e.preventDefault(); });
    }
    var clearBtn = document.getElementById('lrn-clear');
    if (clearBtn) clearBtn.addEventListener('click', async function() {
      if (confirm('确定要清除所有记忆数据？此操作不可撤销。')) { await cb('ResetLearning'); alert('已清除'); }
    });
    var resetBtn = document.getElementById('lrn-reset');
    if (resetBtn) resetBtn.addEventListener('click', async function() {
      if (confirm('确定要重置全部学习状态？这将清除所有学习进度、反馈记录和场景适应数据。此操作不可撤销。')) { await cb('ResetLearningState'); alert('已重置'); }
    });
    /* Partner package */
    var exportBtn = document.getElementById('lrn-export-pkg');
    if (exportBtn) exportBtn.addEventListener('click', async function() {
      var path = await cb('ExportStewardPackage');
      if (path) alert('伴侣包已导出到：' + path);
    });
    var importBtn = document.getElementById('lrn-import-pkg');
    if (importBtn) importBtn.addEventListener('click', async function() {
      if (!confirm('导入伴侣包将覆盖当前配置和记忆数据，确定继续？')) return;
      var r = await cb('ImportStewardPackage');
      if (r) alert(r);
    });
  }

  /* ══════════════════════════════════════════════
     3.5 Agent Settings
     ══════════════════════════════════════════════ */
  function renderAgentSettings(c) {
    var h = '';
    h += '<div class="card"><div class="card-title">Agent 工作流设置</div>';
    h += '<div class="text-muted" style="margin-bottom:12px">控制管家如何处理复合任务。开启后，管家可自主拆解和执行多步骤任务。</div>';

    // Auto-execute toggle
    h += '<div class="setting-row"><span class="setting-label">自主执行</span>';
    h += '<button class="toggle" id="stg-agent-auto"></button></div>';

    // Confirm types
    h += '<div class="card-sub" style="margin-top:8px">需要确认的任务类型</div>';
    var confirmTypes = ['payment', 'contract', 'binding', 'config'];
    var confirmLabels = {payment:'支付操作', contract:'合约签署', binding:'绑定修改', config:'配置修改'};
    confirmTypes.forEach(function(ct) {
      h += '<label style="display:flex;align-items:center;gap:6px;padding:3px 0;font-size:13px;cursor:pointer">';
      h += '<input type="checkbox" class="stg-agent-confirm" value="' + ct + '" checked>';
      h += '<span>' + (confirmLabels[ct] || ct) + '</span></label>';
    });

    // Timeout
    h += '<div class="setting-row"><span class="setting-label">任务超时（分钟）</span>';
    h += '<input class="setting-input" id="stg-agent-timeout" type="number" value="30" style="width:80px"></div>';

    // Max concurrent
    h += '<div class="setting-row"><span class="setting-label">最大并发任务数</span>';
    h += '<input class="setting-input" id="stg-agent-maxconc" type="number" value="1" min="1" max="5" style="width:80px"></div>';

    h += '</div>';

    // Task history
    h += '<div class="card"><div class="card-title">任务历史（最近10个）</div>';
    h += '<div id="stg-agent-history" class="text-muted">暂无任务记录</div></div>';

    h += '<div style="margin-top:10px"><button class="btn btn-primary" id="btn-save-agent">保存Agent设置</button></div>';
    c.innerHTML = h;
    bindAgentSettings();
  }

  function bindAgentSettings() {
    var autoEl = document.getElementById('stg-agent-auto');
    if (autoEl) autoEl.addEventListener('click', function() { this.classList.toggle('on'); });

    var saveBtn = document.getElementById('btn-save-agent');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var auto = document.getElementById('stg-agent-auto').classList.contains('on');
      var types = [];
      document.querySelectorAll('.stg-agent-confirm:checked').forEach(function(cb) { types.push(cb.value); });
      var timeout = parseInt(document.getElementById('stg-agent-timeout').value || 30);
      var maxc = parseInt(document.getElementById('stg-agent-maxconc').value || 1);
      await cb('SaveAgentConfig', {autoExecute:auto, confirmTypes:types, timeoutMin:timeout, maxConcurrent:maxc});
      alert('Agent设置已保存');
    });
  }

  /* ══════════════════════════════════════════════
     4. Model
     ══════════════════════════════════════════════ */
  async function renderModelStg(c) {
    var modelInfo = await cb('GetModelInfo')||{};
    var modelCfg = await cb('GetModelConfig')||{};

    var h = '';

    /* ── Model file selector ── */
    h += '<div class="card"><div class="card-title">模型文件</div>';
    h += '<div class="setting-row">';
    h += '<span class="setting-label">GGUF 模型</span>';
    h += '<button class="btn btn-small" id="mdl-load-file">选择模型文件</button>';
    h += '</div>';
    var fname = (modelInfo.filePath||'').split(/[\\/]/).pop();
    h += '<div class="setting-row"><span class="setting-label">当前文件</span><span class="text-muted">' + (fname||'未加载') + '</span></div>';
    h += '</div>';

    /* ── Model status ── */
    h += '<div class="card"><div class="card-title">模型状态</div>';
    h += '<div class="setting-row"><span class="setting-label">名称</span><span>' + (modelInfo.modelName||'--') + '</span></div>';
    h += '<div class="setting-row"><span class="setting-label">参数量</span><span>' + (modelInfo.paramSize||'--') + '</span></div>';
    h += '<div class="setting-row"><span class="setting-label">量化等级</span><span>' + (modelInfo.quantLevel||'--') + '</span></div>';
    h += '<div class="setting-row"><span class="setting-label">状态</span><span>' + (modelInfo.loaded ? '<span style="color:var(--positive)">已加载</span>' : '<span style="color:var(--muted)">未加载</span>') + '</span></div>';
    h += '</div>';

    /* ── Inference params ── */
    h += '<div class="card"><div class="card-title">推理参数</div>';
    h += '<div class="setting-row"><span class="setting-label">Temperature</span>';
    h += '<div style="display:flex;align-items:center;gap:8px"><input type="range" id="mdl-temperature" min="0" max="200" step="1" value="' + ((modelCfg.temperature||0.7)*100) + '" style="width:160px"><span id="mdl-temperature-val">' + ((modelCfg.temperature||0.7).toFixed(2)) + '</span></div></div>';
    h += '<div class="setting-row"><span class="setting-label">Max Tokens</span><input class="setting-input" id="mdl-maxTokens" type="number" value="' + (modelCfg.maxTokens||2048) + '" style="width:100px"></div>';
    h += '<div class="setting-row"><span class="setting-label">Context Window</span><input class="setting-input" id="mdl-contextWindow" type="number" value="' + (modelCfg.contextWindow||4096) + '" style="width:100px"></div>';
    h += '<div class="setting-row"><span class="setting-label">Batch Size</span><input class="setting-input" id="mdl-batchSize" type="number" value="' + (modelCfg.batchSize||512) + '" style="width:100px"></div>';
    h += '<div class="setting-row"><span class="setting-label">CPU Threads</span><input class="setting-input" id="mdl-threads" type="number" value="' + (modelCfg.threads||4) + '" style="width:100px"></div>';
    h += '<div class="setting-row"><span class="setting-label">流式输出</span><button class="toggle' + (modelCfg.stream!==false?' on':'') + '" id="mdl-stream"></button></div>';
    h += '<div class="setting-row"><span class="setting-label">GPU 后端</span><select class="setting-select" id="mdl-gpu-backend">';
    h += '<option value="cpu"' + (modelCfg.gpuBackend==='cpu'||!modelCfg.gpuBackend?' selected':'') + '>CPU</option>';
    h += '<option value="vulkan"' + (modelCfg.gpuBackend==='vulkan'?' selected':'') + '>Vulkan</option>';
    h += '<option value="rocm"' + (modelCfg.gpuBackend==='rocm'?' selected':'') + '>ROCm</option>';
    h += '</select></div>';
    h += '</div>';

    /* ── Save ── */
    h += '<div style="margin-top:10px"><button class="btn btn-primary" id="btn-save-model">保存模型配置</button></div>';

    c.innerHTML = h;
    bindModelStg();
  }

  function bindModelStg() {
    /* Temperature slider */
    var tSlider = document.getElementById('mdl-temperature'), tVal = document.getElementById('mdl-temperature-val');
    if (tSlider) tSlider.addEventListener('input', function() {
      if (tVal) tVal.textContent = (parseInt(tSlider.value)/100).toFixed(2);
    });
    /* Stream toggle */
    var streamBtn = document.getElementById('mdl-stream');
    if (streamBtn) streamBtn.addEventListener('click', function() { this.classList.toggle('on'); });
    /* Load model file */
    var loadBtn = document.getElementById('mdl-load-file');
    if (loadBtn) loadBtn.addEventListener('click', async function() {
      var file = await cb('OpenFileDialog', '选择GGUF模型', '*.gguf');
      if (file) { await cb('LoadModelFile'); alert('模型文件已加载'); }
    });
    /* Save */
    var saveBtn = document.getElementById('btn-save-model');
    if (saveBtn) saveBtn.addEventListener('click', async function() {
      var data = {
        temperature: parseInt(document.getElementById('mdl-temperature')?.value||70)/100,
        maxTokens: parseInt(document.getElementById('mdl-maxTokens')?.value||2048),
        contextWindow: parseInt(document.getElementById('mdl-contextWindow')?.value||4096),
        batchSize: parseInt(document.getElementById('mdl-batchSize')?.value||512),
        threads: parseInt(document.getElementById('mdl-threads')?.value||4),
        stream: document.getElementById('mdl-stream')?.classList.contains('on') !== false,
        gpuBackend: document.getElementById('mdl-gpu-backend')?.value||'cpu'
      };
      await cb('SaveModelConfig', data);
      alert('模型配置已保存');
    });
  }

  /* ══════════════════════════════════════════════
     5. Config History (Rollback)
     ══════════════════════════════════════════════ */
  async function renderStewardHistory(c) {
    var versions = await cb('GetConfigVersions')||[];

    var h = '';
    h += '<div class="card"><div class="card-title">配置版本历史</div>';
    h += '<div class="text-muted" style="margin-bottom:12px">每次保存管家配置时自动生成版本快照。选择历史版本可回滚到该版本。</div>';

    if (versions.length === 0) {
      h += '<div class="text-muted" style="text-align:center;padding:20px">暂无历史版本记录</div>';
    } else {
      versions.forEach(function(ver) {
        h += '<div class="setting-row" style="align-items:center;padding:10px 12px;margin-bottom:6px;background:var(--bg-panel);border-radius:8px">';
        h += '<div style="flex:1"><div style="font-size:13px;font-weight:600">' + (ver.version||ver.name||'--') + '</div>';
        if (ver.timestamp) h += '<div style="font-size:11px;color:var(--text-hint)">' + esc(ver.timestamp) + '</div></div>';
        h += '<button class="btn btn-small btn-rollback" data-ver="' + (ver.id||ver.version||'') + '">回滚</button>';
        h += '</div>';
      });
    }
    h += '</div>';

    c.innerHTML = h;

    document.querySelectorAll('.btn-rollback').forEach(function(btn) {
      btn.addEventListener('click', async function() {
        var verId = btn.dataset.ver;
        if (!confirm('确定回滚到版本 ' + verId + '？当前未保存的更改将丢失。')) return;
        await cb('RollbackConfig', verId);
        alert('已回滚到版本 ' + verId);
        exports.renderStewardSection('history');
      });
    });
  }

  /* ══════════════════════════════════════════════
     6. Steward About (保留兼容)
     ══════════════════════════════════════════════ */
  async function renderStewardAbout(c) {
    var modelInfo = await cb('GetModelInfo')||{};
    var versions = await cb('GetConfigVersions')||[];

    var h = '';

    /* ── Version ── */
    h += '<div class="card"><div class="card-title">管家信息</div>';
    h += '<div class="setting-row"><span class="setting-label">版本</span><span>v5.0</span></div>';
    h += '<div class="setting-row"><span class="setting-label">平台</span><span>Sovexis 分布式智能节点</span></div>';
    h += '<div class="setting-row"><span class="setting-label">模型</span><span>' + (modelInfo.modelName||'未加载') + '</span></div>';
    h += '<div class="setting-row"><span class="setting-label">量化</span><span>' + (modelInfo.quantLevel||'--') + '</span></div>';
    h += '</div>';

    /* ── Evolution records ── */
    h += '<div class="card"><div class="card-title">进化记录</div>';
    h += '<div class="text-muted">管家会根据您的使用习惯持续学习和进化。以下为关键里程碑记录。</div>';
    h += '<div style="margin-top:8px;max-height:160px;overflow-y:auto">';
    var evoRecords = [
      {date:'2026-06-10', event:'管家升级至 v5.0，支持多模态交互'},
      {date:'2026-05-20', event:'记忆系统重构，引入分层记忆架构'},
      {date:'2026-04-15', event:'新增伴侣包导入/导出功能'},
      {date:'2026-03-01', event:'工具系统上线，支持 6 项内置技能'},
      {date:'2026-02-10', event:'人格配置系统 v1.0 发布'},
      {date:'2026-01-05', event:'Sovexis 节点管家核心框架搭建完成'}
    ];
    evoRecords.forEach(function(rec) {
      h += '<div style="padding:4px 0;border-bottom:1px solid var(--border);font-size:13px">';
      h += '<span style="color:var(--muted);margin-right:8px">' + rec.date + '</span>';
      h += '<span>' + rec.event + '</span></div>';
    });
    h += '</div></div>';

    /* ── Config version history ── */
    h += '<div class="card"><div class="card-title">配置版本历史</div>';
    if (versions.length === 0) {
      h += '<div class="text-muted">暂无历史版本记录</div>';
    } else {
      versions.forEach(function(ver) {
        h += '<div class="setting-row" style="align-items:center">';
        h += '<div style="flex:1"><span>' + (ver.version||'--') + '</span><span class="text-muted" style="margin-left:8px;font-size:12px">' + (ver.timestamp||'') + '</span></div>';
        h += '<button class="btn btn-small btn-rollback" data-ver="' + (ver.id||'') + '">回滚</button>';
        h += '</div>';
      });
    }
    h += '</div>';

    c.innerHTML = h;

    /* Bind rollback buttons */
    document.querySelectorAll('.btn-rollback').forEach(function(btn) {
      btn.addEventListener('click', async function() {
        var verId = btn.dataset.ver;
        if (!confirm('确定回滚到版本 ' + verId + '？当前未保存的更改将丢失。')) return;
        await cb('RollbackConfig', verId);
        alert('已回滚到版本 ' + verId);
        exports.renderStewardSection('about');
      });
    });
  }

  /* ══════════════════════════════════════════════
     Make steward render fns accessible for flyout
     ══════════════════════════════════════════════ */
  exports.renderPersonality = renderPersonality;
  exports.renderToolsStg = renderToolsStg;
  exports.renderLanguage = renderLanguage;
  exports.renderLearning = renderLearning;
  exports.renderModelStg = renderModelStg;
  exports.renderStewardAbout = renderStewardAbout;
  exports.renderStewardHistory = renderStewardHistory;

})(window.Settings = {});

// bridge helper
function cb(m, ...a) { return (window.go?.main?.App?.[m]?.(...a)) ?? Promise.resolve(null); }
