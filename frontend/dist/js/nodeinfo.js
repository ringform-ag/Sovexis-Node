/* ══════════════════════════════════════════════
   nodeinfo.js — 节点信息弹窗模块
   ══════════════════════════════════════════════ */
(function(exports) {
  'use strict';

  exports.openNodeInfo = async function() {
    var d = await cb('GetDashboardData');
    var ips = await cb('GetLanIPs')||[];
    var cfg = await cb('GetSettings')||{};
    var st = d?d.status||{}:{}, cr = d?d.credit||{};
    var running = st.running===true, uptime = running?fmtU(st.uptime):'--';
    var did = st.boundDid||'未绑定';
    var c = document.getElementById('nodeinfo-body');
    c.innerHTML = [
      field('节点名称', '<input class="setting-input" id="ni-name" value="'+(cfg.nodeName||'Sovexis Node')+'" style="width:100%">'),
      field('节点类型', '个人节点 <span class="text-muted">（服务商即将开放）</span>'),
      field('DID', did+'<span class="nodeinfo-copy" onclick="navigator.clipboard.writeText(\''+did+'\')">复制</span>'),
      field('版本', 'v5.0'),
      field('运行时间', uptime),
      field('LAN IP', (ips.join(', ')||'--')),
      field('绑定状态', st.bindingStatus||'unbound'),
      field('信用等级', 'LV '+(cr.level||1))
    ].join('');
    document.getElementById('modal-nodeinfo').classList.add('show');
    // Save button
    var save = document.createElement('button');
    save.className = 'btn btn-primary btn-small';
    save.textContent = '保存';
    save.style.marginTop = '8px';
    save.addEventListener('click', async function() {
      var name = document.getElementById('ni-name').value||'';
      await cb('SaveSettings', {nodeName:name});
      var el = document.getElementById('sb-logo-letter');
      if (el) el.textContent = (name||'S')[0].toUpperCase();
      exports.closeNodeInfo();
    });
    c.appendChild(save);
  };

  exports.closeNodeInfo = function() {
    document.getElementById('modal-nodeinfo').classList.remove('show');
  };

  function field(label, value) {
    return '<div class="nodeinfo-field"><div class="nodeinfo-label">'+label+'</div><div class="nodeinfo-value">'+value+'</div></div>';
  }
  function fmtU(sec) { if(!sec)return'--'; var d=Math.floor(sec/86400),h=Math.floor((sec%86400)/3600),m=Math.floor((sec%3600)/60); return d>0?d+'d '+h+'h':h>0?h+'h '+m+'m':m+'m'; }
})(window.NodeInfo = {});

function cb(m, ...a) { return (window.go?.main?.App?.[m]?.(...a)) ?? Promise.resolve(null); }
