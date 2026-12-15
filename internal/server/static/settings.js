'use strict';

// What has been chosen on the page, kept in this browser.
//
// A shared link brings its sender's choices. Those are used in this tab only,
// along with any changes made there, so that the visitor's own are not lost.
const settings = {
  usual: {
    base: 'bureau', palette: 'bureau', dark: '0', 'rain-style': 'smooth',
    opacity: '100', 'street-opacity': '60', length: '7', features: '{}', layer: '',
  },
  shared: JSON.parse(sessionStorage.getItem('shared') || 'null'),

  get(name) {
    return (this.shared ? this.shared[name] : localStorage.getItem(name)) ?? this.usual[name];
  },

  set(name, value) {
    if (!this.shared) return localStorage.setItem(name, value);
    this.shared[name] = value;
    sessionStorage.setItem('shared', JSON.stringify(this.shared));
    history.replaceState(null, '', location.pathname); // or reloading would undo the change
  },

  // open takes the choices from a link made by shareLink in app.js. What the
  // link does not mention is as usual, whatever this visitor prefers.
  open(query) {
    if (!query.has('map')) return;
    const street = query.get('map') === 'street';
    const chosen = { base: street ? 'street' : 'bureau', dark: query.has('dark') ? '1' : '0' };
    if (query.has('palette')) chosen.palette = query.get('palette');
    if (['squares', 'smooth', 'realistic'].includes(query.get('rain'))) chosen['rain-style'] = query.get('rain');
    if (query.has('opacity')) chosen[street ? 'street-opacity' : 'opacity'] = query.get('opacity');
    if (query.get('frames') === 'all') chosen.length = '0';
    if (street && query.has('layer')) chosen.layer = query.get('layer');
    const features = name => (query.get(name) || '').split(',').filter(Boolean);
    chosen.features = JSON.stringify(Object.fromEntries(
      [...features('show').map(f => [f, true]), ...features('hide').map(f => [f, false])]));
    this.shared = chosen;
    sessionStorage.setItem('shared', JSON.stringify(chosen));

    const [lat, lon, zoom] = (query.get('at') || '').split(',').map(Number);
    if ([lat, lon, zoom].every(Number.isFinite)) sessionStorage.setItem('street-view', JSON.stringify({ lat, lon, zoom }));
    else sessionStorage.removeItem('street-view');
  },
};
settings.open(new URLSearchParams(location.search));

// This is loaded before the page is drawn, so that a dark one does not start white.
document.documentElement.classList.toggle('dark', settings.get('dark') === '1');
