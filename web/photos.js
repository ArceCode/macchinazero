'use strict';

// Shrink photos on the device and send them together with the form. Drawing
// to a canvas also leaves behind the location and camera data in the file.
{
  const picker = document.querySelector('.photo-picker:not(.track-picker)');
  const form = picker.closest('form');
  const input = picker.querySelector('input[type=file]');
  const list = picker.querySelector('.photo-list');
  const add = picker.querySelector('[data-add-photos]');
  const status = picker.querySelector('[role=status]');
  const limit = Number(picker.dataset.limit);
  const tracks = form.querySelector('.track-picker');
  const trackInput = tracks.querySelector('input');
  const addTrack = tracks.querySelector('[data-add-track]');
  const trackStatus = tracks.querySelector('[role=status]');
  let photos = [], track = null, preparing = false;
  tracks.hidden = false;
  picker.hidden = false;

  const kept = () => form.querySelectorAll('[name=remove]:not(:checked):not([data-track])').length;
  const room = () => limit - kept() - photos.length;

  function update() {
    add.disabled = preparing || room() <= 0;
    addTrack.disabled = preparing;
    form.querySelector('.post-options button').disabled = preparing || form.hasAttribute('data-short');
  }
  function fit(canvas,source,limit) {
    const scale = Math.min(1,limit / Math.max(source.width,source.height));
    canvas.width = Math.max(1,Math.round(source.width * scale));
    canvas.height = Math.max(1,Math.round(source.height * scale));
    const ctx = canvas.getContext('2d',{alpha:false});
    ctx.imageSmoothingQuality = 'high';
    ctx.fillStyle = '#fff';
    ctx.fillRect(0,0,canvas.width,canvas.height);
    ctx.drawImage(source,0,0,canvas.width,canvas.height);
  }
  async function shrink(file) {
    const output = document.createElement('canvas');
    try {
      const bitmap = await createImageBitmap(file,{imageOrientation:'from-image'});
      try { fit(output,bitmap,1600); } finally { bitmap.close(); }
      for (const quality of [.88,.75,.6,.4]) {
        const blob = await new Promise(resolve => output.toBlob(resolve,'image/jpeg',quality));
        if (!blob || blob.size > 1000 * 1024) continue;
        // A small canvas needs no blob: or data: exception in the CSP.
        const preview = document.createElement('canvas');
        fit(preview,output,320);
        return {file:new File([blob],'photo.jpg',{type:'image/jpeg'}),preview};
      }
    } catch { /* Unsupported or corrupt file. */ }
    finally { output.width = output.height = 0; }
    return null;
  }
  function show(photo) {
    const row = document.createElement('div');
    row.className = 'photo-item';
    const remove = document.createElement('button');
    remove.type = 'button';
    remove.className = 'secondary';
    remove.textContent = /*t:photo_remove*/'Remove';
    remove.onclick = () => {
      photos = photos.filter(p => p !== photo);
      row.remove();
      status.textContent = '';
      update();
      add.focus();
    };
    row.append(photo.preview,remove);
    list.append(row);
  }
  add.onclick = () => input.click();
  input.onchange = async () => {
    const files = [...input.files];
    input.value = '';
    preparing = true;
    update();
    let message = '';
    for (const file of files) {
      if (room() <= 0) {
        message = /*t:photo_limit*/'You can use up to %d photos.'.replace('%d',limit);
        break;
      }
      status.textContent = /*t:chat_preparing*/'Preparing…';
      const photo = file.size > 40 * 1024 * 1024 ? null : await shrink(file);
      if (!photo) {
        message = /*t:chat_bad_image*/'Could not read this image. Try a JPEG, PNG or WebP file.';
        continue;
      }
      photos.push(photo);
      show(photo);
    }
    preparing = false;
    status.textContent = message;
    update();
  };

  // Send only positions and elevations. Names, times and sensor data never
  // leave the device. The server cuts the surroundings of each start and end.
  const meters = (a,b) => {
    const rad = Math.PI / 180, x = Math.sin((b.lat - a.lat) * rad / 2), y = Math.sin((b.lon - a.lon) * rad / 2);
    return 12742017.6 * Math.asin(Math.min(1,Math.sqrt(x * x + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * y * y)));
  };
  function readTracks(text) {
    const doc = new DOMParser().parseFromString(text,'application/xml');
    const all = (node,name) => [...node.getElementsByTagNameNS('*',name)];
    if (doc.documentElement.localName !== 'gpx' || all(doc,'parsererror').length) return [];
    const points = nodes => nodes.map(node => {
      const ele = all(node,'ele')[0]?.textContent.trim();
      return {lat:parseFloat(node.getAttribute('lat')),lon:parseFloat(node.getAttribute('lon')),ele:ele ? Number(ele) : NaN};
    }).filter(p => Math.abs(p.lat) <= 90 && Math.abs(p.lon) <= 180);
    const read = (name,segments) => all(doc,name).map(node => ({
      start:Date.parse(all(node,'time').find(time => time.parentNode.localName === 'trkpt')?.textContent),
      lines:segments(node).map(points).filter(line => line.length > 1)
    })).filter(part => part.lines.length);
    const recorded = read('trk',node => all(node,'trkseg').map(segment => all(segment,'trkpt')));
    return recorded.length ? recorded : read('rte',node => [all(node,'rtept')]);
  }
  // Drop points closer than the step. The first and the last stay, because
  // the server must recognize where each recording begins and ends.
  function thin(line,step) {
    const out = [line[0]];
    for (const p of line.slice(1,-1)) if (meters(out.at(-1),p) >= step) out.push(p);
    out.push(line.at(-1));
    return out;
  }
  function writeTracks(parts) {
    for (let step = 0; step < 5000; step = step * 2 || 5) {
      const thinned = parts.map(part => part.lines.map(line => step ? thin(line,step) : line));
      if (thinned.flat(2).length > 20000) continue;
      return '<gpx>' + thinned.map(lines => '<trk>' + lines.map(line => '<trkseg>' + line.map(p =>
        `<trkpt lat="${p.lat.toFixed(6)}" lon="${p.lon.toFixed(6)}">` +
        (Number.isFinite(p.ele) ? `<ele>${p.ele.toFixed(1)}</ele>` : '') + '</trkpt>').join('') + '</trkseg>').join('') + '</trk>').join('') + '</gpx>';
    }
    return null;
  }
  addTrack.onclick = () => trackInput.click();
  trackInput.onchange = async () => {
    const files = [...trackInput.files].sort((a,b) => a.name.localeCompare(b.name,undefined,{numeric:true}));
    trackInput.value = '';
    if (!files.length) return;
    preparing = true;
    track = null;
    update();
    trackStatus.textContent = /*t:chat_preparing*/'Preparing…';
    let message = /*t:track_bad*/'Could not read this track. Use a GPX file.';
    try {
      const parts = [];
      for (const file of files) {
        const read = file.size > 40 * 1024 * 1024 ? [] : readTracks(await file.text());
        if (!read.length) throw Error('unreadable track');
        parts.push(...read);
      }
      // Daily files can have any name. Without all the times keep their order.
      if (parts.every(part => part.start)) parts.sort((a,b) => a.start - b.start);
      const text = writeTracks(parts);
      if (text) {
        track = new File([text],'track.gpx',{type:'application/gpx+xml'});
        let total = 0;
        for (const line of parts.flatMap(part => part.lines)) {
          for (let i = 1; i < line.length; i++) total += meters(line[i - 1],line[i]);
        }
        const km = Math.max(1,Math.round(total / 1000));
        message = /*t:track_ready*/'Track ready: %d km.'.replace('%d',km);
        const distance = form.querySelector('[name=distance]');
        if (distance && !distance.value) distance.value = km;
      }
    } catch { /* Explained by the message. */ }
    preparing = false;
    trackStatus.textContent = message;
    update();
  };
  form.addEventListener('change',update);

  // Without new files the browser submits the form as usual. Otherwise stay
  // on the page, so a refusal never loses the answers or the photos.
  form.addEventListener('submit',async event => {
    if (preparing || form.inert) return event.preventDefault();
    if (!photos.length && !track) return;
    event.preventDefault();
    const body = new FormData(form);
    for (const photo of photos) body.append('photo',photo.file);
    if (track) body.append('track',track);
    let error = form.querySelector('.post-error');
    if (error) error.hidden = true;
    let message = /*t:photo_uncertain*/'Could not confirm the upload. Check your contributions before trying again.';
    form.inert = true;
    status.textContent = /*t:photo_sending*/'Sending files…';
    try {
      const result = await fetch(form.action,{method:'POST',body,redirect:'error',headers:{'X-Fragment':'photos'}});
      const path = result.headers.get('Location');
      if ((result.status === 201 || result.status === 204) && path?.startsWith('/item/')) {
        location.assign(path);
        return;
      }
      if (result.status >= 400 && result.status < 500 && result.headers.get('Content-Type')?.startsWith('text/plain')) {
        message = await result.text();
      }
    } catch { /* The report may already have reached the server. */ }
    form.inert = false;
    status.textContent = '';
    if (!error) {
      error = document.createElement('p');
      error.className = 'notice post-error';
      error.setAttribute('role','alert');
      form.querySelector('.post-options').before(error);
    }
    error.textContent = message;
    error.hidden = false;
    error.scrollIntoView({block:'center'});
  });
  // A page restored by the Back button must accept a new submission.
  window.addEventListener('pageshow',() => {
    form.inert = false;
    status.textContent = '';
    update();
  });
}
