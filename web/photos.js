'use strict';

// Shrink photos on the device and send them together with the form. Drawing
// to a canvas also leaves behind the location and camera data in the file.
{
  const picker = document.querySelector('.photo-picker');
  const form = picker.closest('form');
  const input = picker.querySelector('input[type=file]');
  const list = picker.querySelector('.photo-list');
  const add = picker.querySelector('[data-add-photos]');
  const status = picker.querySelector('[role=status]');
  const limit = Number(picker.dataset.limit);
  let photos = [], preparing = false;
  picker.hidden = false;

  const kept = () => form.querySelectorAll('[name=remove]:not(:checked)').length;
  const room = () => limit - kept() - photos.length;

  function update() {
    add.disabled = preparing || room() <= 0;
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
  form.addEventListener('change',update);

  // Without new photos the browser submits the form as usual. Otherwise stay
  // on the page, so a refusal never loses the answers or the photos.
  form.addEventListener('submit',async event => {
    if (preparing || form.inert) return event.preventDefault();
    if (!photos.length) return;
    event.preventDefault();
    const body = new FormData(form);
    for (const photo of photos) body.append('photo',photo.file);
    let error = form.querySelector('.post-error');
    if (error) error.hidden = true;
    let message = /*t:photo_uncertain*/'Could not confirm the upload. Check your contributions before trying again.';
    form.inert = true;
    status.textContent = /*t:photo_sending*/'Sending photos…';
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
