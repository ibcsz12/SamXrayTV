(function () {
  'use strict';

  var API_BASE = 'http://127.0.0.1:18080';
  var PASS_KEY = 'samxray_pass';
  var S = null;
  var busy = false;
  var refreshing = false;
  var pingBusy = false;
  var pings = {};
  var pingFor = '';
  var lastErrShown = '';
  var toastTimer = null;
  var passTried = false;

  function $(id) { return document.getElementById(id); }

  function getPass() {
    try { return localStorage.getItem(PASS_KEY) || 'admin'; } catch (e) { return 'admin'; }
  }
  function setPass(p) {
    try { localStorage.setItem(PASS_KEY, p); } catch (e) {}
  }
  function b64(s) {
    try { return btoa(unescape(encodeURIComponent(s))); } catch (e) { return btoa(s); }
  }
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c];
    });
  }

  function api(path, body) {
    var opt = { method: 'GET', headers: {} };
    opt.headers['Authorization'] = 'Basic ' + b64('admin:' + getPass());
    if (body !== undefined) {
      opt.method = 'POST';
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    return fetch(API_BASE + path, opt).then(function (r) {
      if (r.status === 401) {
        showPassModal(passTried ? 'Неверный пароль' : '');
        passTried = true;
        var err = new Error('unauthorized');
        err.unauthorized = true;
        throw err;
      }
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    });
  }

  function toast(msg, isErr) {
    var el = $('toast');
    el.textContent = msg;
    el.className = 'toast' + (isErr ? ' err' : '');
    el.hidden = false;
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.hidden = true; }, 3200);
  }

  function cleanName(name) {
    var s = String(name || '');
    if (typeof Array.from === 'function') {
      var cps = Array.from(s);
      if (cps.length >= 2) {
        var a = cps[0].codePointAt(0), b = cps[1].codePointAt(0);
        if (a >= 0x1F1E6 && a <= 0x1F1FF && b >= 0x1F1E6 && b <= 0x1F1FF) {
          s = cps.slice(2).join('').replace(/^[\s\-–—·|]+/, '');
        }
      }
    }
    return s.replace(/^\s+|\s+$/g, '') || String(name || '');
  }
  function flagOf(name) {
    var s = String(name || '');
    for (var i = 0; i < s.length - 1; i++) {
      var a = s.charCodeAt(i), b = s.charCodeAt(i + 1);
      if (a >= 0xD83C && a <= 0xD83C && b >= 0xDDE6 && b <= 0xDDFF) {
        var a2 = s.charCodeAt(i + 2), b2 = s.charCodeAt(i + 3);
        if (i + 3 < s.length && a2 >= 0xD83C && a2 <= 0xD83C && b2 >= 0xDDE6 && b2 <= 0xDDFF) {
          return s.substr(i, 4);
        }
      }
    }
    return '🌐';
  }
  function protoLabel(p) {
    p = String(p || 'vless').toLowerCase();
    if (p === 'shadowsocks') return 'SS';
    if (p === 'socks') return 'SOCKS5';
    return p.toUpperCase();
  }
  function protoChips(s) {
    if (!s) return '';
    var p = String(s.protocol || 'vless').toLowerCase();
    var parts = ['<span class="chip">' + esc(protoLabel(p)) + '</span>'];
    if (p === 'vless' || p === 'vmess' || p === 'trojan' || p === 'shadowsocks') {
      if (s.type) parts.push('<span class="chip type">' + esc(String(s.type).toUpperCase()) + '</span>');
      if (s.security && s.security !== 'none') parts.push('<span class="chip sec">' + esc(String(s.security).toUpperCase()) + '</span>');
    }
    return parts.join('');
  }

  function selectedServer() {
    if (!S || S.selected < 0 || !S.servers) return null;
    for (var i = 0; i < S.servers.length; i++) {
      if (S.servers[i].index === S.selected) return S.servers[i];
    }
    return null;
  }
  function serverLabel() {
    var s = selectedServer();
    return s ? cleanName(s.name) : 'Авто — лучший пинг';
  }
  function fmtDateTime(ts) {
    if (!ts) return '';
    try { return new Date(ts * 1000).toLocaleString('ru-RU'); } catch (e) { return ''; }
  }
  function plural(n, one, few, many) {
    var m10 = n % 10, m100 = n % 100;
    if (m10 === 1 && m100 !== 11) return one;
    if (m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14)) return few;
    return many;
  }

  function latBadge(idx, order) {
    var v = pings[idx];
    if (v === undefined) {
      if (!pingBusy) return '';
      var d = Math.round((order || 0) * 22);
      return '<span class="lat-dots" data-ping-idx="' + idx + '" style="--d:' + d + 'ms"><i></i><i></i><i></i></span>';
    }
    if (v < 0) return '<span class="lat bad" data-ping-idx="' + idx + '">timeout</span>';
    var cls = v < 120 ? 'ok' : (v < 350 ? 'mid' : 'bad');
    return '<span class="lat ' + cls + '" data-ping-idx="' + idx + '">' + v + ' ms</span>';
  }

  function updatePing(idx) {
    var el = document.querySelector('[data-ping-idx="' + idx + '"]');
    if (!el) return;
    var tmp = document.createElement('span');
    tmp.innerHTML = latBadge(idx, 0);
    if (tmp.firstChild) el.parentNode.replaceChild(tmp.firstChild, el);
  }

  function consumePingLine(line) {
    var obj;
    try { obj = JSON.parse(line); } catch (e) { return; }
    if (obj && obj.i !== undefined) {
      pings[obj.i] = obj.ms;
      updatePing(obj.i);
    }
  }

  function buildServerHtml() {
    if (!S) return '<div class="empty">Загрузка…</div>';
    var servers = S.servers || [];
    if (!servers.length) {
      return '<div class="empty">Серверов нет — добавьте подписку в веб-панели SamXrayTV</div>';
    }
    var rows = [];
    var autoSel = S.selected < 0;
    rows.push(
      '<button type="button" class="srv-row' + (autoSel ? ' sel' : '') + '" data-srv="-1">' +
        '<span class="flag"><span class="flag-glyph">🚀</span></span>' +
        '<span class="srv-main"><span class="srv-name">Авто — лучший пинг</span>' +
        '<span class="srv-meta-row"><span class="addr">Выбирает лучший сервер подписки</span></span></span>' +
        (autoSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
      '</button>'
    );
    var rowOrder = 0;
    for (var i = 0; i < servers.length; i++) {
      var srv = servers[i];
      var isSel = S.selected === srv.index;
      rows.push(
        '<button type="button" class="srv-row' + (isSel ? ' sel' : '') + '" data-srv="' + srv.index + '">' +
          '<span class="flag"><span class="flag-glyph">' + esc(flagOf(srv.name)) + '</span></span>' +
          '<span class="srv-main">' +
            '<span class="srv-name">' + esc(cleanName(srv.name)) + '</span>' +
            '<span class="srv-meta-row">' + protoChips(srv) +
            '<span class="addr">' + esc(srv.address) + ':' + srv.port + '</span></span>' +
          '</span>' +
          latBadge(srv.index, rowOrder++) +
          (isSel ? '<span class="srv-check">✓</span>' : '<span class="srv-arrow">›</span>') +
        '</button>'
      );
    }
    return rows.join('');
  }

  function renderList(force) {
    var list = $('serverList');
    if (pingBusy && !force && list._html) return;
    var wasInside = list.contains(document.activeElement);
    var focusedSrv = null;
    if (wasInside && document.activeElement && document.activeElement.getAttribute) {
      focusedSrv = document.activeElement.getAttribute('data-srv');
    }
    var html = buildServerHtml();
    if (list._html === html) return;
    list._html = html;
    list.innerHTML = html;
    if (wasInside) {
      var target = null;
      if (focusedSrv !== null) target = list.querySelector('[data-srv="' + focusedSrv + '"]');
      if (!target) target = list.querySelector('.srv-row');
      if (target) target.focus();
    }
  }

  function render(st) {
    S = st;
    var servers = st.servers || [];
    var sig = (st.subURL || '') + '|' + servers.length + '|' + (st.updatedAt || '');
    if (sig !== pingFor) {
      pings = {};
      pingFor = sig;
    }
    var running = !!st.running;
    var waiting = !running && !!st.enabled;
    var mode = running ? 'on' : (waiting ? 'wait' : 'off');
    document.body.setAttribute('data-state', mode);

    var statusText = running ? 'Подключено' : (waiting ? 'Подключение…' : 'Отключено');
    $('pill').className = 'pill' + (running ? ' on' : (waiting ? ' wait' : ''));
    $('pillText').textContent = statusText;
    $('stateBig').textContent = statusText;
    $('stateHint').textContent = running ? ('VPN активен · ' + serverLabel())
      : (waiting ? 'Подключение к серверу…'
      : (servers.length ? 'Нажмите для подключения' : 'Сначала добавьте подписку'));
    $('stStatus').textContent = statusText;
    $('stServer').textContent = serverLabel();

    var power = $('powerBtn');
    power.disabled = busy || waiting || (!servers.length && !running && !st.enabled);

    $('btnRefresh').disabled = busy || !st.subURL;
    $('btnDelete').disabled = busy || !st.subURL;
    $('btnPing').disabled = busy || pingBusy || !servers.length;

    var meta = [];
    if (st.title) meta.push(st.title);
    meta.push(servers.length + ' ' + plural(servers.length, 'сервер', 'сервера', 'серверов'));
    if (st.updatedAt) meta.push('обновлено ' + fmtDateTime(st.updatedAt));
    $('srvMeta').textContent = meta.join(' · ');

    renderList();

    if (st.lastError) {
      if (st.lastError !== lastErrShown) {
        lastErrShown = st.lastError;
        toast(st.lastError, true);
      }
    } else {
      lastErrShown = '';
    }
  }

  function renderOffline() {
    document.body.setAttribute('data-state', 'off');
    $('pill').className = 'pill';
    $('pillText').textContent = 'Нет связи';
    $('stateBig').textContent = 'Нет связи';
    $('stateHint').textContent = 'Проверьте, запущен ли SamXrayTV на ТВ';
    $('stStatus').textContent = 'Панель недоступна';
  }

  function refresh() {
    if (refreshing) return;
    refreshing = true;
    api('/api/status').then(function (st) {
      refreshing = false;
      render(st);
    }).catch(function (e) {
      refreshing = false;
      if (!e || !e.unauthorized) renderOffline();
    });
  }

  function toggleVPN() {
    if (!S || busy) return;
    var on = !(S.running || S.enabled);
    busy = true;
    if (S) render(S);
    api('/api/toggle', { enabled: on }).then(function (r) {
      busy = false;
      render(r);
    }).catch(function (e) {
      busy = false;
      if (S) render(S);
      if (!e || !e.unauthorized) toast('Ошибка: ' + (e && e.message ? e.message : e), true);
    });
  }

  function selectServer(idx) {
    if (busy || !S) return;
    busy = true;
    api('/api/select', { selected: idx }).then(function (r) {
      busy = false;
      render(r);
    }).catch(function (e) {
      busy = false;
      if (!e || !e.unauthorized) toast('Ошибка: ' + (e && e.message ? e.message : e), true);
    });
  }

  function refreshSub() {
    if (!S || busy) return;
    if (!S.subURL) { toast('Нет активной подписки', true); return; }
    busy = true;
    var btn = $('btnRefresh');
    btn.classList.add('spinning');
    if (S) render(S);
    api('/api/sub', { url: S.subURL }).then(function (r) {
      busy = false;
      btn.classList.remove('spinning');
      render(r);
      if (r && r.lastError) toast(r.lastError, true);
      else toast('Подписка обновлена');
    }).catch(function (e) {
      busy = false;
      btn.classList.remove('spinning');
      if (!e || !e.unauthorized) {
        if (S) render(S);
        toast('Ошибка обновления: ' + (e && e.message ? e.message : e), true);
      }
    });
  }

  function pingAll() {
    if (!S || pingBusy) return;
    if (!(S.servers && S.servers.length)) { toast('Нет серверов', true); return; }
    pingBusy = true;
    pings = {};
    render(S);
    renderList(true);
    var headers = { 'Authorization': 'Basic ' + b64('admin:' + getPass()), 'Content-Type': 'application/json' };
    var finish = function () {
      pingBusy = false;
      if (S) render(S);
    };
    fetch(API_BASE + '/api/ping', {
      method: 'POST',
      headers: headers,
      body: JSON.stringify({ index: -1, stream: true })
    }).then(function (resp) {
      if (resp.status === 401) {
        showPassModal();
        var err = new Error('unauthorized');
        err.unauthorized = true;
        throw err;
      }
      if (!resp.ok) throw new Error('ping ' + resp.status);
      if (!resp.body || !resp.body.getReader || !window.TextDecoder) {
        return resp.text().then(function (txt) {
          var lines = txt.split('\n');
          for (var i = 0; i < lines.length; i++) {
            if (lines[i].trim()) consumePingLine(lines[i]);
          }
        });
      }
      var reader = resp.body.getReader();
      var dec = new TextDecoder();
      var buf = '';
      var pump = function () {
        return reader.read().then(function (chunk) {
          if (chunk.done) {
            if (buf.trim()) consumePingLine(buf);
            return;
          }
          buf += dec.decode(chunk.value, { stream: true });
          var nl;
          while ((nl = buf.indexOf('\n')) >= 0) {
            var line = buf.slice(0, nl).trim();
            buf = buf.slice(nl + 1);
            if (line) consumePingLine(line);
          }
          return pump();
        });
      };
      return pump();
    }).catch(function (e) {
      pings = {};
      if (!e || !e.unauthorized) toast('Ошибка пинга: ' + (e && e.message ? e.message : e), true);
    }).then(finish);
  }

  function askDelete() {
    if (!S || busy) return;
    if (!S.subURL) { toast('Нет активной подписки', true); return; }
    $('confirmText').textContent = S.subURL;
    $('confirmModal').hidden = false;
    setTimeout(function () { $('confirmCancel').focus(); }, 30);
  }

  function doDelete() {
    var url = S && S.subURL;
    if (!url) { $('confirmModal').hidden = true; return; }
    $('confirmModal').hidden = true;
    busy = true;
    api('/api/sub/delete', { url: url }).then(function (r) {
      busy = false;
      pings = {};
      render(r);
      toast('Подписка удалена');
      var pw = $('powerBtn');
      if (pw && !pw.disabled) pw.focus();
    }).catch(function (e) {
      busy = false;
      if (!e || !e.unauthorized) toast('Ошибка удаления: ' + (e && e.message ? e.message : e), true);
    });
  }

  function showPassModal(msg) {
    $('passErr').hidden = !msg;
    $('passErr').textContent = msg || '';
    $('passModal').hidden = false;
    setTimeout(function () {
      var inp = $('passInput');
      inp.value = '';
      inp.focus();
    }, 30);
  }
  function submitPass() {
    var p = $('passInput').value;
    if (!p) { $('passErr').hidden = false; $('passErr').textContent = 'Введите пароль'; return; }
    setPass(p);
    $('passModal').hidden = true;
    passTried = false;
    refresh();
  }

  // Focus traversal for the TV remote (Chromium on Tizen does not guarantee
  // spatial navigation across our custom layout).
  function visibleModal() {
    var ids = ['confirmModal', 'passModal'];
    for (var i = 0; i < ids.length; i++) {
      var m = $(ids[i]);
      if (m && !m.hidden) return m;
    }
    return null;
  }
  function focusables() {
    var root = visibleModal() || document;
    var els = root.querySelectorAll('button, input');
    var out = [];
    for (var i = 0; i < els.length; i++) {
      if (!els[i].disabled && els[i].offsetParent !== null) out.push(els[i]);
    }
    return out;
  }
  function moveFocus(key) {
    var list = focusables();
    if (!list.length) return;
    var cur = document.activeElement;
    if (list.indexOf(cur) < 0) { list[0].focus(); return; }
    var cr = cur.getBoundingClientRect();
    var cx = cr.left + cr.width / 2, cy = cr.top + cr.height / 2;
    var best = null, bestScore = 1e12;
    for (var i = 0; i < list.length; i++) {
      var el = list[i];
      if (el === cur) continue;
      var r = el.getBoundingClientRect();
      var ex = r.left + r.width / 2, ey = r.top + r.height / 2;
      var dx = ex - cx, dy = ey - cy;
      var primary, perp;
      if (key === 37) { if (dx > -4) continue; primary = -dx; perp = Math.abs(dy); }
      else if (key === 39) { if (dx < 4) continue; primary = dx; perp = Math.abs(dy); }
      else if (key === 38) { if (dy > -4) continue; primary = -dy; perp = Math.abs(dx); }
      else if (key === 40) { if (dy < 4) continue; primary = dy; perp = Math.abs(dx); }
      else continue;
      var score = primary + perp * 2.2;
      if (score < bestScore) { bestScore = score; best = el; }
    }
    if (best) best.focus();
  }

  function hideModals() {
    $('confirmModal').hidden = true;
    $('passModal').hidden = true;
  }
  function exitApp() {
    try {
      if (window.tizen && tizen.application) {
        var cur = tizen.application.getCurrentApplication();
        if (cur && cur.exit) { cur.exit(); return; }
      }
    } catch (e) {}
    try { window.close(); } catch (e) {}
  }
  function handleBack() {
    if (visibleModal()) { hideModals(); return; }
    exitApp();
  }

  document.addEventListener('keydown', function (ev) {
    var k = ev.keyCode;
    if (k === 37 || k === 38 || k === 39 || k === 40) {
      if (visibleModal()) {
        if (k === 40 || k === 38) { ev.preventDefault(); }
        moveFocus(k);
        ev.preventDefault();
        return;
      }
      // Let the list scroll with focus on rows; move between controls.
      moveFocus(k);
      ev.preventDefault();
      return;
    }
    if (k === 27) {
      if (visibleModal()) { ev.preventDefault(); hideModals(); }
      return;
    }
    if (k === 10009 || k === 461) { // Tizen Back / Samsung TV Back
      ev.preventDefault();
      handleBack();
      return;
    }
    if (k === 13 && document.activeElement === $('passInput')) {
      ev.preventDefault();
      submitPass();
    }
  });

  // Samsung Tizen TVs deliver the remote Back key as the tizenhwkey event.
  window.addEventListener('tizenhwkey', function (ev) {
    var name = '';
    try { name = ev.keyName || ''; } catch (e) {}
    if (name === 'back') handleBack();
  });

  $('powerBtn').addEventListener('click', toggleVPN);
  $('btnRefresh').addEventListener('click', refreshSub);
  $('btnPing').addEventListener('click', pingAll);
  $('btnDelete').addEventListener('click', askDelete);
  $('confirmCancel').addEventListener('click', function () { $('confirmModal').hidden = true; });
  $('confirmOk').addEventListener('click', doDelete);
  $('passOk').addEventListener('click', submitPass);

  $('serverList').addEventListener('click', function (ev) {
    var el = ev.target;
    while (el && el !== this && !(el.classList && el.classList.contains('srv-row'))) el = el.parentNode;
    if (!el || el === this) return;
    var raw = el.getAttribute('data-srv');
    if (raw === null) return;
    selectServer(parseInt(raw, 10));
  });

  if (window.tizen && tizen.application) {
    try {
      var app = tizen.application.getCurrentApplication();
      if (app && app.addBackKeyHandler) {
        app.addBackKeyHandler({ onBack: function () { handleBack(); } });
      }
    } catch (e) {}
  }

  refresh();
  setTimeout(function () { $('powerBtn').focus(); }, 120);
  setInterval(refresh, 2000);
})();
