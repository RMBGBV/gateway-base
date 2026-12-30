'use strict';
const $ = id => document.getElementById(id);
let token = sessionStorage.getItem('token') || '', filled = false, timer;
const names = {ppp0: 'mobile network', wlan0: 'Wi-Fi', eth0: 'Ethernet'};

function say(text) { $('message').textContent = text || ''; $('message').hidden = !text; }

async function api(method, path, body) {
  let res;
  try {
    res = await fetch('/v1' + path, {method, headers: {Authorization: 'Bearer ' + token, ...(body && {'Content-Type': 'application/json'})}, body: body && JSON.stringify(body)});
  } catch { throw new Error('Cannot reach the gateway. Check that you are on the same network.'); }
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && path !== '/session') show(false);
  if (!res.ok) throw new Error(data.error || 'Something went wrong');
  return data;
}

// Runs an action with its button disabled, and shows any problem.
async function act(button, busyText, fn) {
  const text = button.textContent;
  button.disabled = true; button.textContent = busyText; say();
  try { await fn(); } catch (e) { say(e.message); }
  button.disabled = false; button.textContent = text;
}

function show(signedIn) {
  clearTimeout(timer);
  $('login').hidden = signedIn; $('app').hidden = $('signout').hidden = !signedIn;
  if (!signedIn) { token = ''; filled = false; sessionStorage.removeItem('token'); $('pin').focus(); }
}

function fact(k, v) {
  const t = document.createElement('dt'), d = document.createElement('dd');
  t.textContent = k; d.textContent = v; $('facts').append(t, d);
}

function render(s) {
  const u = s.uplink, h = s.hardware;
  $('serial').textContent = s.name;
  $('headline').textContent = u.online ? 'Online' : u.active ? 'No internet' : 'Not connected';
  $('detail').textContent = u.online ? `Connected through ${names[u.active]}${u.usingBackup ? ', the backup' : ''}.` : 'The gateway cannot reach the internet yet.';
  $('facts').replaceChildren();
  fact('Mobile network', h.lte.present ? [h.lte.state, h.lte.operator, h.lte.signalPercent + '% signal'].filter(Boolean).join(', ') : h.lte.state);
  fact('Bluetooth', h.bluetooth.powered ? 'on' : 'not working');
  fact('Thread', s.config.thread ? [h.thread.state, h.thread.networkName].filter(Boolean).join(', ') : 'off');
  if (h.battery.present) fact('Battery', s.config.battery ? `${h.battery.percent}%, ${h.battery.status.toLowerCase()}` : 'off');
  for (const [i, why] of Object.entries(u.problems || {})) fact(names[i][0].toUpperCase() + names[i].slice(1) + ' problem', why);
  $('pending').hidden = !s.pending;
  if (s.pending) $('left').textContent = s.pending.secondsLeft;
  if (!filled) {
    filled = true;
    const c = s.config;
    $('name').value = c.name; $('mode').value = c.uplink; $('thread').checked = c.thread; $('battery').checked = c.battery;
    $('color').value = c.ring.color; $('brightness').value = c.ring.brightness;
    $('battery').parentElement.hidden = !h.battery.present;
    $('product').hidden = !s.product.fields.length; $('productName').textContent = s.product.name;
    $('fields').replaceChildren(...s.product.fields.flatMap(f => field(f, c.fields[f.key] || '')));
    $('wifi').hidden = $('mode').value !== 'wifi';
  }
}

// Builds the input for one product setting.
function field(f, value) {
  const el = document.createElement(f.type === 'choice' ? 'select' : 'input'), label = document.createElement('label'), help = document.createElement('small');
  el.id = 'field-' + f.key; el.dataset.key = f.key; el.required = !!f.required; el.autocomplete = 'off';
  label.htmlFor = el.id; help.textContent = f.help || ''; label.append(f.label + ' ', help);
  if (f.type === 'choice') el.append(new Option('', ''), ...f.options.map(o => new Option(o.label, o.value)));
  el.value = value;
  if (f.type !== 'bleDevice') return [label, el];
  const find = document.createElement('button'), list = document.createElement('ul');
  find.type = 'button'; find.textContent = 'Find devices'; el.placeholder = 'Bluetooth address';
  find.onclick = () => act(find, 'Searching…', async () => {
    const found = await api('GET', '/ble/devices');
    list.replaceChildren(...found.map(d => {
      const li = document.createElement('li'), b = document.createElement('button');
      b.type = 'button'; b.textContent = `${d.name || 'Unnamed device'} · ${d.address} · ${d.rssi} dBm`;
      b.onclick = () => { el.value = d.address; list.replaceChildren(); };
      li.append(b); return li;
    }));
    if (!found.length) say('No devices found. Switch the device on and hold it close.');
  });
  return [label, el, find, list];
}

async function refresh() {
  clearTimeout(timer);
  if (!token) return;
  try { render(await api('GET', '/status')); show(true); } catch (e) { if (token) say(e.message); }
  clearTimeout(timer);
  if (token) timer = setTimeout(refresh, 3000);
}

$('login').onsubmit = e => { e.preventDefault(); act(e.submitter || $('login').querySelector('button'), 'Signing in…', async () => {
  token = (await api('POST', '/session', {pin: $('pin').value})).token;
  sessionStorage.setItem('token', token); $('pin').value = ''; await refresh();
}); };
$('signout').onclick = async () => { await api('DELETE', '/session').catch(() => {}); show(false); };
$('product').onsubmit = e => { e.preventDefault(); act(e.submitter, 'Saving…', async () => {
  await api('PATCH', '/config', {fields: Object.fromEntries([...$('fields').querySelectorAll('[data-key]')].map(i => [i.dataset.key, i.value.trim()]))}); await refresh();
}); };
$('general').onsubmit = e => { e.preventDefault(); act(e.submitter, 'Saving…', async () => {
  await api('PATCH', '/config', {name: $('name').value, thread: $('thread').checked, battery: $('battery').checked, ring: {color: $('color').value, brightness: +$('brightness').value}}); await refresh();
}); };
$('finish').onclick = () => act($('finish'), 'Finishing…', async () => { await api('POST', '/setup/finish'); show(false); say('Setup is finished.'); });
$('restart').onclick = () => act($('restart'), 'Restarting…', async () => { await api('POST', '/restart'); show(false); say('The gateway is restarting.'); });
$('mode').onchange = async () => {
  $('wifi').hidden = $('mode').value !== 'wifi';
  if ($('mode').value !== 'wifi' || $('networks').children.length) return;
  try { $('networks').replaceChildren(...(await api('GET', '/wifi/networks')).map(n => { const o = document.createElement('option'); o.value = n.ssid; o.label = n.signalPercent + '% signal'; return o; })); } catch { /* the name can still be typed */ }
};
$('uplink').onsubmit = e => { e.preventDefault(); act($('uplink').querySelector('button'), 'Connecting…', async () => {
  const body = {mode: $('mode').value};
  if (body.mode === 'wifi' && $('ssid').value) body.wifi = {ssid: $('ssid').value, password: $('password').value};
  await api('PUT', '/uplink', body); $('password').value = ''; await refresh(); $('pending').scrollIntoView();
}); };
$('keep').onclick = () => act($('keep'), 'Saving…', async () => { await api('POST', '/uplink/confirm'); filled = false; await refresh(); });
$('undo').onclick = () => act($('undo'), 'Going back…', async () => { await api('POST', '/uplink/cancel'); filled = false; await refresh(); });
if (token) refresh(); else show(false);
