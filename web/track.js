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

  button.onclick = async () => {
    button.disabled = true;
    try {
      const [answer] = await Promise.all([
        fetch(box.dataset.track),
        load('leaflet.css','link',href => ({rel:'stylesheet',href})),
        load('leaflet.js','script',src => ({src}))
      ]);
      if (!answer.ok) throw Error('missing track');
      const doc = new DOMParser().parseFromString(await answer.text(),'application/xml');
      const lines = [...doc.getElementsByTagNameNS('*','trkseg')].map(segment =>
        [...segment.getElementsByTagNameNS('*','trkpt')].map(p => [Number(p.getAttribute('lat')),Number(p.getAttribute('lon'))]));
      const place = box.querySelector('.track-map');
      place.replaceChildren();
      place.classList.add('live');
      // A page scrolled with the wheel must not get stuck on the map.
      const map = L.map(place,{scrollWheelZoom:false});
      map.attributionControl.setPrefix(false);
      const route = L.polyline(lines,{color:'#c9452b',weight:4,opacity:.85});
      map.fitBounds(route.getBounds(),{padding:[16,16]});
      // The tile service requires the address of the site, not of the page.
      L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png',{
        maxZoom:19,
        referrerPolicy:'strict-origin',
        attribution:'© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>'
      }).addTo(map);
      route.addTo(map);
      map.on('click',() => map.scrollWheelZoom.enable());
      button.remove();
      note.remove();
    } catch {
      button.disabled = false;
      note.textContent = /*t:track_map_failed*/'Could not load the map. Try again.';
    }
  };
}
