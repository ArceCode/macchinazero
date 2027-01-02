'use strict';

// The page shows a drawing of the route. Contact the map service only after
// a click, and load the map library only then.
for (const box of document.querySelectorAll('.track')) {
  const button = box.querySelector('[data-show-map]');
  const note = box.querySelector('[data-map-note]');
  button.hidden = note.hidden = false;

  const load = (name,tag,attrs) => new Promise((resolve,reject) => {
    const node = document.createElement(tag);
    const own = new URL(script.src);
    Object.assign(node,attrs(`/static/${name}?v=${own.searchParams.get('v')}`),{onload:resolve,onerror:reject});
    document.head.append(node);
  });
  const script = document.querySelector('script[src^="/static/track.js"]');

  // The same file serves the cursor and the map.
  let reading;
  const route = () => reading ||= (async () => {
    const answer = await fetch(box.dataset.track);
    if (!answer.ok) throw Error('missing track');
    const doc = new DOMParser().parseFromString(await answer.text(),'application/xml');
    return [...doc.getElementsByTagNameNS('*','trkseg')].map(segment =>
      [...segment.getElementsByTagNameNS('*','trkpt')].map(p => [Number(p.getAttribute('lat')),Number(p.getAttribute('lon'))]));
  })().catch(error => {
    reading = null; // Allow another attempt.
    throw error;
  });
  const cursor = {move:null,redraw() {}};
  const relief = box.querySelector('.track-relief');
  if (relief) followRelief(box,relief,route,cursor);

  button.onclick = async () => {
    button.disabled = true;
    try {
      const [lines] = await Promise.all([
        route(),
        load('leaflet.css','link',href => ({rel:'stylesheet',href})),
        load('leaflet.js','script',src => ({src}))
      ]);
      const place = box.querySelector('.track-map');
      place.replaceChildren();
      place.classList.add('live');
      // A page scrolled with the wheel must not get stuck on the map.
      const map = L.map(place,{scrollWheelZoom:false});
      map.attributionControl.setPrefix(false);
      const drawn = L.polyline(lines,{color:'#c9452b',weight:4,opacity:.85});
      map.fitBounds(drawn.getBounds(),{padding:[16,16]});
      // The tile service requires the address of the site, not of the page.
      L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png',{
        maxZoom:19,
        referrerPolicy:'strict-origin',
        attribution:'© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>'
      }).addTo(map);
      drawn.addTo(map);
      let marker;
      cursor.move = point => {
        marker ||= L.circleMarker(point,{radius:8,color:'#fff',weight:3,fillColor:'#c9452b',fillOpacity:1,interactive:false}).addTo(map);
        marker.setLatLng(point);
        // Follow the point when the reader has zoomed in.
        map.panInside(point,{padding:[30,30],animate:false});
      };
      cursor.redraw();
      map.on('click',() => map.scrollWheelZoom.enable());
      button.remove();
      note.remove();
    } catch {
      button.disabled = false;
      note.textContent = /*t:track_map_failed*/'Could not load the map. Try again.';
    }
  };
}

// Drag along the elevation profile, or use the arrow keys, to see where each
// climb is. The point appears on the drawing, or on the map once it is open.
function followRelief(box,relief,route,cursor) {
  const total = Number(relief.dataset.meters), lowest = Number(relief.dataset.lowest);
  const span = Math.max(Number(relief.dataset.highest) - lowest,100); // As in drawProfile.
  const number = (value,digits) => value.toLocaleString(document.documentElement.lang,
    {minimumFractionDigits:digits,maximumFractionDigits:digits,useGrouping:'always'});
  const add = (parent,name) => {
    const node = document.createElement('div');
    node.className = name;
    parent.append(node);
    return node;
  };
  const line = add(relief,'track-line'), dot = add(relief,'track-dot');
  const spot = add(box.querySelector('.track-map'),'track-dot');
  const text = document.createElement('small');
  text.textContent = /*t:track_drag*/'Drag the cursor along the profile to see each point on the route.';
  relief.after(text);
  relief.tabIndex = 0;
  for (const [name,value] of Object.entries({role:'slider','aria-label':/*t:track_cursor*/'Position along the route',
    'aria-valuemin':0,'aria-valuemax':100,'aria-valuenow':0})) relief.setAttribute(name,value);
  spot.hidden = dot.hidden = true;
  let at = 0, moved = false, data, loading;

  const load = () => loading ||= (async () => {
    const [lines,profile] = await Promise.all([route(),fetch(relief.querySelector('img').src).then(r => r.ok ? r.text() : '')]);
    // The second path of the drawing is the line of the elevations.
    const path = new DOMParser().parseFromString(profile,'image/svg+xml').querySelectorAll('path')[1]?.getAttribute('d') || '';
    const heights = path.slice(1).split('L').map(pair => pair.split(' ').map(Number));
    if (!lines.length || heights[0].length < 2) throw Error('missing track');
    const steps = [];
    let length = 0;
    for (const points of lines) {
      points.forEach((p,i) => {
        if (i) length += apart(points[i - 1],p);
        steps.push({at:length,p,first:!i});
      });
    }
    const lats = lines.flat().map(p => p[0]), lons = lines.flat().map(p => p[1]);
    const range = list => list.reduce(([a,b],v) => [Math.min(a,v),Math.max(b,v)],[Infinity,-Infinity]);
    data = {steps,length,heights,lat:range(lats),lon:range(lons)};
    draw();
  })().catch(() => { loading = null; });

  const apart = (a,b) => {
    const rad = Math.PI / 180, x = Math.sin((b[0] - a[0]) * rad / 2), y = Math.sin((b[1] - a[1]) * rad / 2);
    return Math.asin(Math.min(1,Math.sqrt(x * x + Math.cos(a[0] * rad) * Math.cos(b[0] * rad) * y * y)));
  };
  // Find the first entry at or after a value, and how far it is from the previous one.
  function between(list,value,key) {
    let low = 0, high = list.length - 1;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (key(list[middle]) < value) low = middle + 1; else high = middle;
    }
    const b = list[low], a = list[Math.max(0,low - 1)], gap = key(b) - key(a);
    return [a,b,gap > 0 ? Math.max(0,Math.min(1,(value - key(a)) / gap)) : 1];
  }
  const mix = (a,b,f) => a + (b - a) * f;

  function draw() {
    line.style.left = at * 100 + '%';
    if (!data || !moved) return;
    const [a,b,f] = between(data.steps,at * data.length,step => step.at);
    const point = b.first ? b.p : [mix(a.p[0],b.p[0],f),mix(a.p[1],b.p[1],f)];
    const [c,d,g] = between(data.heights,at * 640,pair => pair[0]);
    const y = mix(c[1],d[1],g);
    dot.hidden = false;
    dot.style.left = at * 100 + '%';
    dot.style.top = y / 96 * 100 + '%';
    if (cursor.move) {
      cursor.move(point);
    } else {
      // The same projection as drawShape.
      const {lat,lon} = data, squeeze = Math.max(.01,Math.cos((lat[0] + lat[1]) / 2 * Math.PI / 180));
      const width = (lon[1] - lon[0]) * squeeze, height = lat[1] - lat[0];
      const scale = Math.min(608 / Math.max(width,1e-6),288 / Math.max(height,1e-6));
      spot.hidden = false;
      spot.style.left = (320 + ((point[1] - lon[0]) * squeeze - width / 2) * scale) / 640 * 100 + '%';
      spot.style.top = (160 - (point[0] - lat[0] - height / 2) * scale) / 320 * 100 + '%';
    }
    text.textContent = /*t:track_here*/'km %1 · elevation %2 m'.replace('%1',number(at * total / 1000,1))
      .replace('%2',number(Math.round(lowest + (92 - y) / 84 * span),0));
    relief.setAttribute('aria-valuenow',Math.round(at * 100));
    relief.setAttribute('aria-valuetext',text.textContent);
  }
  function go(value) {
    at = Math.max(0,Math.min(1,value));
    moved = true;
    load();
    draw();
  }
  const follow = event => {
    const area = relief.getBoundingClientRect();
    go((event.clientX - area.left) / area.width);
  };
  relief.onpointerdown = event => {
    if (event.button) return;
    relief.setPointerCapture(event.pointerId);
    follow(event);
  };
  // A mouse only has to pass over the profile. A finger has to drag.
  relief.onpointermove = event => {
    if (event.pointerType === 'mouse' || relief.hasPointerCapture(event.pointerId)) follow(event);
  };
  relief.querySelector('img').draggable = false;
  relief.onkeydown = event => {
    const to = {ArrowRight:at + .01,ArrowUp:at + .01,ArrowLeft:at - .01,ArrowDown:at - .01,
      PageUp:at + .1,PageDown:at - .1,Home:0,End:1}[event.key];
    if (to === undefined || event.ctrlKey || event.metaKey || event.altKey) return;
    event.preventDefault();
    go(to);
  };
  cursor.redraw = draw;
}
