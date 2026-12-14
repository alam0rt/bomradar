'use strict';

const $ = id => document.getElementById(id);

function element(tag, props = {}, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}

const productID = location.pathname.slice(1);
const viewSuffix = productID.slice(-1);
const imageSize = 512;
const refreshMs = 60_000;

let radar; // the last reply from /api

// ---- Appearance ----

$('dark').checked = localStorage.getItem('dark') === '1';
$('dark').onchange = () => {
  localStorage.setItem('dark', $('dark').checked ? '1' : '0');
  document.documentElement.classList.toggle('dark', $('dark').checked);
  recolour();
};

$('opacity').value = localStorage.getItem('opacity') || '100';
$('opacity').oninput = () => {
  localStorage.setItem('opacity', $('opacity').value);
  frameBox.style.opacity = $('opacity').value / 100;
};

let palette = localStorage.getItem('palette') || 'bureau';
$('palette').onchange = () => {
  palette = $('palette').value;
  localStorage.setItem('palette', palette);
  recolour();
};

async function listPalettes() {
  const palettes = await (await fetch('/api/palettes')).json();
  $('palette').append(...palettes.map(p => element('option', { value: p.slug, textContent: p.label })));
  if (!palettes.some(p => p.slug === palette)) { // saved by some other version
    palette = palettes[0].slug;
    recolour();
  }
  $('palette').value = palette;
  if (viewSuffix === 'I') {
    $('palette').disabled = true;
    $('palette').title = 'Doppler wind is always in the Bureau\'s colours';
  }
}

// The server does the colouring, so that it is the same for every client.
function styleQuery() {
  const query = [];
  if (palette !== 'bureau') query.push('palette=' + encodeURIComponent(palette));
  if ($('dark').checked) query.push('dark');
  return query.join('&');
}
const styled = url => styleQuery() ? `${url}?${styleQuery()}` : url;

function recolour() {
  $('picture').href = `?format=png${styleQuery() && '&' + styleQuery()}`;
  drawLayers();
  if (radar) setFrames();
}

// ---- Map layers ----

// Bottom to top, with the radar images between the two lists.
const below = [['topography', 'Topography', true], ['waterways', 'Lakes & major rivers', false]];
const above = [
  ['range', 'Range', true],
  ['roads', 'Roads', false],
  ['rail', 'Railways', false],
  ['wthrDistricts', 'Forecast districts', false],
  ['catchments', 'River catchments', false],
  ['locations', 'Locations', true],
];
const features = [['observations', 'Weather observations', false], ['here', 'My location', true], ...below, ...above];

const map = $('map');
const layerImages = {};
const frameBox = element('div', { className: 'frames' });
const stationBox = element('div');
const originMark = element('div', { className: 'origin', hidden: true });
const hereMark = element('div', { className: 'here', hidden: true, title: 'Your location' });
frameBox.style.opacity = $('opacity').value / 100;

function addLayer(name) {
  layerImages[name] = element('img', { alt: '', hidden: true });
  map.append(layerImages[name]);
}
addLayer('legend');
addLayer('background');
below.forEach(([name]) => addLayer(name));
map.append(frameBox);
above.forEach(([name]) => addLayer(name));
map.append(stationBox, hereMark, originMark);

const defaults = Object.fromEntries(features.map(([name, , on]) => [name, on]));
const shown = { ...defaults, ...JSON.parse(localStorage.getItem('features') || '{}') };

for (const [name, label] of features) {
  const box = element('input', { type: 'checkbox', id: 'f-' + name });
  box.onchange = () => setFeatures({ [name]: box.checked });
  $('features').append(element('label', {}, box, label));
}

function setFeatures(changes) {
  Object.assign(shown, changes);
  localStorage.setItem('features', JSON.stringify(shown));
  drawLayers();
}
const setAll = on => setFeatures(Object.fromEntries(features.map(([name]) => [name, on])));
$('hide-all').onclick = () => setAll(false);
$('show-all').onclick = () => setAll(true);
$('reset').onclick = () => setFeatures(defaults);

function drawLayers() {
  for (const [name] of features) $('f-' + name).checked = shown[name];
  map.classList.toggle('with-observations', shown.observations);
  drawHere();
  if (!radar) return;
  const urls = { ...radar.layers, legend: radar.legend };
  for (const [name, img] of Object.entries(layerImages)) {
    const on = name === 'legend' || name === 'background' || shown[name];
    img.hidden = !on;
    // Fetch only the layers that have been asked for.
    if (on && img.getAttribute('src') !== styled(urls[name])) {
      img.onerror = () => { img.hidden = true; };
      img.src = styled(urls[name]);
    }
  }
}

// ---- Animation ----

let frames = []; // { url, time, img }, oldest first
let current = 0;
let playing = true;
let sweeping = false;
let direction = 1;
let delay = 300;
let timer;

$('length').value = localStorage.getItem('length') || '7';
$('length').onchange = () => {
  localStorage.setItem('length', $('length').value);
  setFrames();
};

function setFrames() {
  const old = new Map(frames.map(f => [f.url, f]));
  const atEnd = current >= frames.length - 1;
  const currentTime = frames[current]?.time.getTime();
  frames = radar.frames.slice(-Number($('length').value)).map(({ url, time }) => {
    url = styled(url);
    if (old.has(url)) return old.get(url);
    const frame = { url, time: new Date(time), img: element('img', { alt: '', src: url }) };
    frame.img.onerror = () => { // try again at the next refresh
      frames = frames.filter(f => f !== frame);
      frame.img.remove();
      showFrame(Math.min(current, frames.length - 1));
    };
    return frame;
  });
  frameBox.replaceChildren(...frames.map(f => f.img));
  const i = frames.findIndex(f => f.time.getTime() === currentTime);
  showFrame(atEnd || i < 0 ? frames.length - 1 : i);
}

function showFrame(i) {
  current = Math.max(i, 0);
  const frame = frames[current];
  frames.forEach(f => f.img.classList.toggle('shown', f === frame));
  $('frame-number').textContent = frame ? `Frame ${current + 1} of ${frames.length}` : 'No images';
  $('frame-time').textContent = frame ? localTime(frame.time) : '';
}

function localTime(date) {
  return new Intl.DateTimeFormat('en-AU', {
    timeZone: radar.timezone, hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
    day: '2-digit', month: '2-digit', year: 'numeric', timeZoneName: 'short',
  }).format(date).replace(/^(.*), (.*)$/, '$2 $1');
}

function advance() {
  const last = frames.length - 1;
  if (last > 0 && frames.every(f => f.img.complete)) {
    if (!sweeping) direction = 1;
    if (sweeping && current === last) direction = -1;
    if (sweeping && current === 0) direction = 1;
    showFrame((current + direction + frames.length) % frames.length);
  }
  schedule();
}

function schedule() {
  clearTimeout(timer);
  // Pause on the newest image, as the Bureau's page does.
  if (playing) timer = setTimeout(advance, current === frames.length - 1 ? delay * 3 : delay);
}

function setPlaying(on) {
  playing = on;
  $('play').classList.toggle('playing', on);
  schedule();
}

function step(by) {
  setPlaying(false);
  if (frames.length) showFrame((current + by + frames.length) % frames.length);
}

function changeDelay(by) {
  delay = Math.min(4000, Math.max(50, delay + by));
  schedule();
}

$('play').onclick = () => setPlaying(!playing);
$('back').onclick = () => step(-1);
$('forward').onclick = () => step(1);
$('slower').onclick = () => changeDelay(50);
$('faster').onclick = () => changeDelay(-50);
$('sweep').onclick = () => {
  sweeping = !sweeping;
  $('sweep').setAttribute('aria-pressed', sweeping);
};

document.addEventListener('keydown', e => {
  if (e.ctrlKey || e.altKey || e.metaKey || e.target.closest('select, input')) return;
  const button = { ArrowLeft: 'back', ArrowRight: 'forward', ' ': 'play', '-': 'slower', '+': 'faster', '=': 'faster' }[e.key];
  // Space already presses whichever button has focus.
  if (!button || (e.key === ' ' && e.target.closest('button, a'))) return;
  e.preventDefault();
  $(button).click();
});

// ---- Pointer ----

const origin = { x: imageSize / 2, y: imageSize / 2 }; // in image pixels

function pointerPosition(e) {
  const box = map.getBoundingClientRect();
  const scale = imageSize / box.width;
  return { x: (e.clientX - box.left) * scale, y: (e.clientY - box.top) * scale };
}

// How far b is from a, in km east and north.
function offset(a, b) {
  const kmPerPixel = radar.range_km / (imageSize / 2);
  return { east: (b.x - a.x) * kmPerPixel, north: (a.y - b.y) * kmPerPixel };
}

const bearingOf = ({ east, north }) => (Math.atan2(east, north) * 180 / Math.PI + 360) % 360;
const eastText = km => `${Math.abs(Math.round(km))} km ${Math.round(km) < 0 ? 'West' : 'East'}`;
const northText = km => `${Math.abs(Math.round(km))} km ${Math.round(km) < 0 ? 'South' : 'North'}`;

// The maps are azimuthal equidistant: straight lines from the radar, at the
// centre, have their true length and bearing.
function coordinates(point) {
  const { east, north } = offset({ x: imageSize / 2, y: imageSize / 2 }, point);
  const rad = Math.PI / 180;
  const angle = Math.hypot(east, north) / 6371;
  const bearing = Math.atan2(east, north);
  const lat0 = radar.lat * rad;
  const lat = Math.asin(Math.sin(lat0) * Math.cos(angle) + Math.cos(lat0) * Math.sin(angle) * Math.cos(bearing));
  const lon = radar.lon * rad + Math.atan2(
    Math.sin(bearing) * Math.sin(angle) * Math.cos(lat0),
    Math.cos(angle) - Math.sin(lat0) * Math.sin(lat));
  return { lat: lat / rad, lon: lon / rad };
}

// The reverse: where a place is on the image, which may be outside it.
function pixelAt({ lat, lon }) {
  const rad = Math.PI / 180;
  const lat0 = radar.lat * rad, lat1 = lat * rad, dlon = (lon - radar.lon) * rad;
  const bearing = Math.atan2(Math.sin(dlon) * Math.cos(lat1),
    Math.cos(lat0) * Math.sin(lat1) - Math.sin(lat0) * Math.cos(lat1) * Math.cos(dlon));
  const pixels = kmBetween(radar, { lat, lon }) / radar.range_km * (imageSize / 2);
  return { x: imageSize / 2 + pixels * Math.sin(bearing), y: imageSize / 2 - pixels * Math.cos(bearing) };
}

function kmBetween(a, b) {
  const rad = Math.PI / 180;
  const h = Math.sin((b.lat - a.lat) * rad / 2) ** 2
    + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * Math.sin((b.lon - a.lon) * rad / 2) ** 2;
  return 2 * 6371 * Math.asin(Math.sqrt(h));
}

map.addEventListener('pointermove', e => {
  const point = pointerPosition(e);
  if (!radar || point.y > imageSize) return clearPointer();
  const from = offset(origin, point);
  const { lat, lon } = coordinates(point);
  $('p-east').textContent = eastText(from.east);
  $('p-north').textContent = northText(from.north);
  $('p-distance').textContent = `${Math.round(Math.hypot(from.east, from.north))} km away`;
  $('p-bearing').textContent = `Bearing ${Math.round(bearingOf(from)) % 360}°`;
  $('p-lat').textContent = `${Math.abs(lat).toFixed(3)}° ${lat < 0 ? 'S' : 'N'}`;
  $('p-lon').textContent = `${Math.abs(lon).toFixed(3)}° ${lon < 0 ? 'W' : 'E'}`;
});

function clearPointer() {
  for (const id of ['p-east', 'p-north', 'p-distance', 'p-bearing', 'p-lat', 'p-lon']) $(id).textContent = ' ';
}
map.addEventListener('pointerleave', clearPointer);

function setOrigin(point, marked) {
  Object.assign(origin, point);
  originMark.hidden = !marked;
  place(originMark, point);
  const from = offset({ x: imageSize / 2, y: imageSize / 2 }, point);
  $('o-east').textContent = eastText(from.east);
  $('o-north').textContent = northText(from.north);
}
map.addEventListener('click', e => {
  const point = pointerPosition(e);
  if (radar && point.y <= imageSize) setOrigin(point, true);
});
$('reset-origin').onclick = () => radar && setOrigin({ x: imageSize / 2, y: imageSize / 2 }, false);

// ---- My location ----

// Kept in this browser and never sent to the server.
const here = () => JSON.parse(localStorage.getItem('here') || 'null');

function drawHere() {
  const point = radar && here() && pixelAt(here());
  hereMark.hidden = !(point && shown.here && point.x >= 0 && point.x <= imageSize && point.y >= 0 && point.y <= imageSize);
  if (point) place(hereMark, point);
}

$('locate').onclick = () => {
  if (!window.isSecureContext) return notice('Browsers only share your location with https sites and localhost.');
  navigator.geolocation.getCurrentPosition(({ coords }) => {
    const me = { lat: coords.latitude, lon: coords.longitude };
    localStorage.setItem('here', JSON.stringify(me));
    const nearest = sites.reduce((a, b) => kmBetween(me, b) < kmBetween(me, a) ? b : a);
    const id = `IDR${nearest.id}${viewSuffix}`;
    if (id === productID) setFeatures({ here: true });
    else location.href = '/' + id;
  }, e => notice(`Could not find your location: ${e.message || 'no reason given'}`), { timeout: 15_000 });
};

// Percentages keep things in place when the map is scaled down.
function place(e, { x, y }) {
  e.style.left = `${100 * x / imageSize}%`;
  e.style.top = `${100 * y / 557}%`;
}

// ---- Observations ----

const number = (v, digits = 0) => v == null ? '' : v.toFixed(digits);
const windText = o => o.wind_kmh == null ? '' : o.wind_kmh === 0 ? 'calm' : `${o.wind_dir ?? ''} ${number(o.wind_kmh)}`.trim();

function drawObservations() {
  const taken = [];
  const marks = [], rows = [];
  for (const o of radar.observations) {
    const mark = element('div', { className: 'station' },
      element('i', { className: 'temp', textContent: number(o.temp_c) }),
      element('i', { className: 'wind', textContent: windText(o) }),
      element('i', { className: 'rain', textContent: o.rain_since_9am_mm ? number(o.rain_since_9am_mm, 1) : '' }));
    place(mark, o);
    // The list is nearest first, so nearer stations win the space. Keep off
    // the copyright banner too.
    if (o.y > 26 && !taken.some(t => Math.abs(t.x - o.x) < 50 && Math.abs(t.y - o.y) < 22)) {
      taken.push(o);
      mark.classList.add('fits');
    }
    marks.push(mark);

    const wind = windText(o) + (o.wind_kmh && o.gust_kmh != null ? `, gust ${number(o.gust_kmh)}` : '');
    const row = element('tr', {},
      element('td', { textContent: o.name }),
      element('td', { textContent: number(o.temp_c, 1) }),
      element('td', { textContent: wind }),
      element('td', { textContent: number(o.rain_since_9am_mm, 1) }));
    row.title = [
      o.apparent_temp_c != null && `Feels like ${number(o.apparent_temp_c, 1)} °C`,
      o.humidity_pct != null && `Humidity ${number(o.humidity_pct)}%`,
      `At ${localTime(new Date(o.time))}`,
    ].filter(Boolean).join('\n');
    row.onmouseenter = () => mark.classList.add('picked');
    row.onmouseleave = () => mark.classList.remove('picked');
    rows.push(row);
  }
  stationBox.replaceChildren(...marks);
  $('observations').replaceChildren(...rows);
  $('obs-note').textContent = radar.observations_error ? 'Some observations could not be loaded.'
    : rows.length ? 'Rain is since 9 am. Point at a station to find it on the map.'
    : 'No observations available.';
}

// ---- Everything else ----

const arrows = { NW: '↖', N: '↑', NE: '↗', W: '←', '': '', E: '→', SW: '↙', S: '↓', SE: '↘' };

function drawPage() {
  document.title = radar.title;
  $('title').textContent = radar.title;
  $('official').href = radar.official_page;
  const state = radar.state.toLowerCase();
  if (['nsw', 'nt', 'qld', 'sa', 'tas', 'vic', 'wa'].includes(state)) {
    $('warnings').href = `https://reg.bom.gov.au/${state}/warnings/`;
    $('warnings').textContent = `Current warnings for ${radar.state}`;
  }

  for (const rainfall of [false, true]) {
    $(rainfall ? 'rainfall-views' : 'radar-views').replaceChildren(
      ...radar.views.filter(v => v.rainfall === rainfall).map(v => {
        if (v.id === radar.id) return element('a', { href: '/' + v.id, textContent: v.label, ariaCurrent: 'page' });
        if (v.available) return element('a', { href: '/' + v.id, textContent: v.label });
        return element('i', { className: 'none', textContent: v.label, title: 'No images from this radar' });
      }));
  }

  const nearby = new Map(radar.nearby.map(n => [n.direction, n]));
  $('nearby').replaceChildren(...Object.entries(arrows).map(([direction, arrow]) => {
    const n = nearby.get(direction);
    if (!n) return element('span');
    const name = `${n.name}, ${Math.round(n.distance_km)} km ${direction}`;
    return element('a', { href: '/' + n.id, textContent: arrow, title: name, ariaLabel: name });
  }));
}

function notice(text) {
  $('notice').hidden = !text;
  $('notice').textContent = text;
}

async function refresh() {
  try {
    const reply = await fetch('/api/' + productID);
    if (!reply.ok) throw new Error(await reply.text());
    radar = await reply.json();
  } catch (e) {
    notice(`Could not update the radar, will keep trying. ${e.message}`);
    return;
  }
  const newest = radar.frames.at(-1);
  if (!newest) notice('There are no images from this radar at the moment. It may be down: check its page on the Bureau\'s site.');
  else if (radar.stale) notice(`No new images since ${localTime(new Date(newest.time))}. The radar may be down: check its page on the Bureau's site.`);
  else notice('');
  drawPage();
  drawLayers();
  drawObservations();
  setFrames();
}

let sites = [];

async function listRadars() {
  const groups = new Map();
  sites = await (await fetch('/api/radars')).json();
  $('locate').disabled = false;
  for (const r of sites) {
    if (!groups.has(r.state)) groups.set(r.state, element('optgroup', { label: r.state }));
    groups.get(r.state).append(element('option', { value: r.id, textContent: r.name }));
  }
  $('radars').append(...groups.values());
  $('radars').value = productID.slice(3, -1);
  $('radars').onchange = () => { location.href = `/IDR${$('radars').value}${viewSuffix}`; };
}

// curl does not follow the redirect from http to https.
$('curl').textContent = `curl ${location.protocol === 'https:' ? location.origin : location.host}/${productID}`;
let refreshed = Date.now();
setInterval(() => {
  // Catches up as soon as a hidden tab is looked at again.
  if (document.hidden || Date.now() - refreshed < refreshMs) return;
  refreshed = Date.now();
  refresh();
}, 1000);
recolour();
setPlaying(true);
listPalettes();
listRadars();
refresh();
