'use strict';

const [token, proof] = location.hash.slice(1).split('.');
history.replaceState(null, '', location.pathname);
const media = openMediaChannel(token, proof);
const byID = (id) => document.getElementById(id);
const canvas = byID('canvas');
const display = canvas.getContext('2d');
const layer = document.createElement('canvas');
const overlay = layer.getContext('2d');

let sources = [];
let selected = -1;
let marks = [];
let undo = [];
let redo = [];
let priorMarkup = null;
let active = null;
let moved = null;
let changed = false;
let saving = false;
let loading = true;
let initialMarkupMissing = false;

async function request(path, options = {}) {
  await media.ready();
  const response = await fetch(path, {
    redirect: 'error',
    ...options,
    headers: { Authorization: 'Bearer ' + token },
    cache: 'no-store'
  });
  if (!response.ok)
    throw new Error(
      'Could not read or save attachments. Return to the terminal and reopen the editor.'
    );
  return response;
}
function status(text) {
  byID('status').textContent = text;
}
function protect(action) {
  return async (...args) => {
    try {
      await action(...args);
    } catch (error) {
      status(error.message);
    }
  };
}
async function imageFrom(blob) {
  const url = URL.createObjectURL(blob);
  try {
    const image = new Image();
    image.src = url;
    await image.decode();
    return image;
  } finally {
    URL.revokeObjectURL(url);
  }
}
function checkpoint(next) {
  undo.push({ marks, priorMarkup });
  marks = next;
  redo = [];
  changed = true;
}
function resetMarks() {
  marks = [];
  undo = [];
  redo = [];
  priorMarkup = null;
  active = null;
  moved = null;
  changed = false;
  initialMarkupMissing = false;
}
function renderControls() {
  const list = byID('sources');
  list.replaceChildren();
  sources.forEach((source, index) => {
    const item = document.createElement('li');
    const button = document.createElement('button');
    button.textContent = source.image
      ? source.name
      : source.name + ' (unavailable)';
    button.setAttribute('aria-pressed', String(index === selected));
    button.onclick = () => {
      selected = index;
      refresh();
    };
    item.append(button);
    list.append(item);
  });
  byID('first').disabled = selected <= 0 || saving;
  byID('remove').disabled = selected < 0 || saving;
  byID('save').disabled =
    saving ||
    loading ||
    initialMarkupMissing ||
    sources.some((source) => !source.image);
  byID('cancel').disabled = saving;
  byID('files').disabled = saving || loading;
  byID('tools').hidden = selected !== 0 || !sources[selected]?.image;
  byID('hint').textContent =
    selected === 0
      ? 'Mark the first image to guide the edit. Select moves a mark.'
      : selected > 0
      ? 'Additional reference image. Move it to first to mark it.'
      : 'Add an image to preview it.';
  byID('undo').disabled = undo.length === 0;
  byID('redo').disabled = redo.length === 0;
  byID('clear').disabled =
    marks.length === 0 && !priorMarkup && !initialMarkupMissing;
}
function refresh() {
  renderControls();
  const image = sources[selected]?.image;
  canvas.hidden = !image;
  if (!image) return;
  canvas.width = layer.width = image.naturalWidth;
  canvas.height = layer.height = image.naturalHeight;
  draw();
}
function unit() {
  return Math.max(1, Math.min(canvas.width, canvas.height) / 200);
}
function stroke(mark) {
  const { tool, points, ink, text } = mark;
  const [a, b = a] = points;
  overlay.save();
  overlay.strokeStyle = overlay.fillStyle = ink;
  overlay.lineWidth = unit();
  overlay.lineCap = overlay.lineJoin = 'round';
  overlay.beginPath();
  const line = (p) => overlay.lineTo(p.x, p.y);
  const move = (p) => overlay.moveTo(p.x, p.y);
  const left = Math.min(a.x, b.x),
    top = Math.min(a.y, b.y);
  const width = Math.abs(a.x - b.x),
    height = Math.abs(a.y - b.y);
  const cx = left + width / 2,
    cy = top + height / 2;
  switch (tool) {
    case 'eraser':
    case 'pen':
      if (tool === 'eraser') {
        overlay.globalCompositeOperation = 'destination-out';
        overlay.lineWidth = 4 * unit();
      }
      move(a);
      points.forEach(line);
      if (points.length === 1) {
        overlay.arc(a.x, a.y, overlay.lineWidth / 2, 0, 2 * Math.PI);
        overlay.fill();
      }
      break;
    case 'text':
      overlay.font = Math.round(6 * unit()) + 'px system-ui';
      overlay.fillText(text, a.x, a.y);
      break;
    case 'line':
    case 'arrow':
      move(a);
      line(b);
      if (tool === 'arrow') {
        const angle = Math.atan2(b.y - a.y, b.x - a.x),
          len = Math.min(Math.hypot(b.x - a.x, b.y - a.y) / 3, 6 * unit());
        for (const sign of [-1, 1]) {
          move(b);
          overlay.lineTo(
            b.x - len * Math.cos(angle + sign * 0.5),
            b.y - len * Math.sin(angle + sign * 0.5)
          );
        }
      }
      break;
    case 'rectangle':
      overlay.rect(left, top, width, height);
      break;
    case 'circle':
      overlay.ellipse(cx, cy, width / 2, height / 2, 0, 0, 2 * Math.PI);
      break;
    case 'heart':
      overlay.moveTo(cx, top + height * 0.24);
      overlay.bezierCurveTo(
        left,
        top - height * 0.4,
        left - width * 0.15,
        cy,
        cx,
        top + height
      );
      overlay.bezierCurveTo(
        left + width * 1.15,
        cy,
        left + width,
        top - height * 0.4,
        cx,
        top + height * 0.24
      );
      break;
    default: {
      const count = tool === 'triangle' ? 3 : tool === 'star' ? 10 : 4;
      for (let i = 0; i < count; i++) {
        const a = (2 * Math.PI * i) / count - Math.PI / 2,
          radius = tool === 'star' && i % 2 ? 0.42 : 1;
        const p = {
          x: cx + (Math.cos(a) * width * radius) / 2,
          y: cy + (Math.sin(a) * height * radius) / 2
        };
        if (i === 0) move(p);
        else line(p);
      }
      overlay.closePath();
    }
  }
  overlay.stroke();
  overlay.restore();
}
function draw() {
  if (!sources[selected]?.image) return;
  display.clearRect(0, 0, canvas.width, canvas.height);
  display.drawImage(sources[selected].image, 0, 0, canvas.width, canvas.height);
  if (selected !== 0) return;
  overlay.clearRect(0, 0, layer.width, layer.height);
  if (priorMarkup)
    overlay.drawImage(priorMarkup, 0, 0, layer.width, layer.height);
  marks.forEach(stroke);
  if (active) stroke(active);
  display.drawImage(layer, 0, 0);
}
function point(event) {
  const bounds = canvas.getBoundingClientRect();
  return {
    x: ((event.clientX - bounds.left) * canvas.width) / bounds.width,
    y: ((event.clientY - bounds.top) * canvas.height) / bounds.height
  };
}
function hit(mark, p) {
  const pad = 3 * unit();
  let x0 = Infinity,
    x1 = -Infinity,
    y0 = Infinity,
    y1 = -Infinity;
  for (const { x, y } of mark.points) {
    x0 = Math.min(x0, x);
    x1 = Math.max(x1, x);
    y0 = Math.min(y0, y);
    y1 = Math.max(y1, y);
  }
  if (mark.tool === 'text') {
    x1 += mark.text.length * 4 * unit();
    y0 -= 6 * unit();
  }
  return (
    p.x >= x0 - pad && p.x <= x1 + pad && p.y >= y0 - pad && p.y <= y1 + pad
  );
}
canvas.onpointerdown = (event) => {
  if (selected !== 0 || saving || active || moved) return;
  const p = point(event),
    tool = byID('tool').value;
  canvas.setPointerCapture(event.pointerId);
  if (tool === 'select') {
    const index = marks.findLastIndex((m) => hit(m, p));
    if (index >= 0) {
      moved = { index, origin: p, previous: marks, original: marks[index] };
    }
    return;
  }
  const text = byID('caption').value;
  if (tool === 'text' && !text) {
    status('Enter text before placing it.');
    return;
  }
  active = { tool, points: [p], ink: byID('ink').value, text };
  draw();
};
canvas.onpointermove = (event) => {
  const p = point(event);
  if (moved) {
    const { index, origin, original } = moved;
    marks = marks.map((mark, i) =>
      i === index
        ? {
            ...original,
            points: original.points.map((pt) => ({
              x: pt.x + p.x - origin.x,
              y: pt.y + p.y - origin.y
            }))
          }
        : mark
    );
  } else if (active) {
    if (active.tool === 'pen' || active.tool === 'eraser')
      active.points.push(p);
    else if (active.tool !== 'text') active.points[1] = p;
  } else {
    return;
  }
  draw();
};
canvas.onpointerup = () => {
  if (active) {
    checkpoint([...marks, active]);
    active = null;
  }
  if (moved) {
    const next = marks;
    marks = moved.previous;
    if (next !== marks) checkpoint(next);
    moved = null;
  }
  refresh();
};
canvas.onpointercancel = () => {
  if (moved) marks = moved.previous;
  moved = null;
  active = null;
  refresh();
};
byID('undo').onclick = () => {
  const restored = undo.pop();
  if (!restored) return;
  redo.push({ marks, priorMarkup });
  ({ marks, priorMarkup } = restored);
  changed = true;
  refresh();
};
byID('redo').onclick = () => {
  const restored = redo.pop();
  if (!restored) return;
  undo.push({ marks, priorMarkup });
  ({ marks, priorMarkup } = restored);
  changed = true;
  refresh();
};
byID('clear').onclick = () => {
  checkpoint([]);
  priorMarkup = null;
  initialMarkupMissing = false;
  refresh();
};
byID('tool').onchange = () => {
  byID('text-label').hidden = byID('tool').value !== 'text';
};
byID('remove').onclick = () => {
  if (selected === 0) resetMarks();
  sources.splice(selected, 1);
  selected = Math.min(selected, sources.length - 1);
  refresh();
};
byID('first').onclick = () => {
  sources.unshift(...sources.splice(selected, 1));
  resetMarks();
  selected = 0;
  refresh();
};
async function add(files) {
  if (saving || loading) return;
  const batch = Array.from(files);
  if (sources.length + batch.length > 16)
    throw new Error('An edit accepts up to 16 source images.');
  loading = true;
  renderControls();
  try {
    const entries = [];
    for (const file of batch) {
      if (!['image/png', 'image/webp', 'image/jpeg'].includes(file.type))
        throw new Error('Choose a PNG, JPEG, or WebP image.');
      entries.push({
        file,
        image: await imageFrom(file),
        name: file.name || 'Pasted image'
      });
    }
    sources.push(...entries);
    if (selected < 0 && sources.length) selected = 0;
  } finally {
    loading = false;
    refresh();
  }
}
byID('files').onchange = protect(async (e) => {
  await add(e.target.files);
  e.target.value = '';
});
document.ondragover = (e) => e.preventDefault();
document.ondrop = protect(async (e) => {
  e.preventDefault();
  await add(e.dataTransfer.files);
});
document.onpaste = protect(async (e) => {
  if (e.clipboardData.files.length) {
    e.preventDefault();
    await add(e.clipboardData.files);
  }
});
function finish(text) {
  document.querySelector('main').hidden = true;
  document.querySelector('header div').hidden = true;
  status(text);
}
byID('save').onclick = protect(async () => {
  if (saving || loading) return;
  saving = true;
  renderControls();
  try {
    const form = new FormData();
    for (const source of sources) {
      if (source.file) form.append('source', source.file);
      else form.append('keep', String(source.index));
    }
    if (priorMarkup && !changed) {
      form.append('keepMarkup', 'true');
    } else if (marks.length || priorMarkup) {
      selected = 0;
      refresh();
      const png = await new Promise((resolve, reject) =>
        layer.toBlob(
          (blob) =>
            blob
              ? resolve(blob)
              : reject(new Error('Could not encode the markup layer.')),
          'image/png'
        )
      );
      form.append('markup', png, 'markup.png');
    }
    const payload = new Response(form);
    await media.send(payload.headers.get('Content-Type'), await payload.blob());
    finish(
      'Attachments are ready. Return to the terminal to review and submit.'
    );
  } finally {
    saving = false;
    renderControls();
  }
});
byID('cancel').onclick = protect(async () => {
  if (saving) return;
  saving = true;
  renderControls();
  try {
    await request('/cancel', { method: 'POST' });
    finish('Changes discarded. Return to the terminal.');
  } finally {
    saving = false;
    renderControls();
  }
});
protect(async () => {
  const initial = await (await request('/inputs')).json();
  for (const [index, name] of initial.sources.entries()) {
    let image = null;
    try {
      image = await imageFrom(await (await request('/input/' + index)).blob());
    } catch {
      status('Remove or replace unavailable sources before saving.');
    }
    sources.push({ index, name, image });
  }
  if (initial.markup) {
    try {
      priorMarkup = await imageFrom(
        await (await request('/input/markup')).blob()
      );
    } catch {
      initialMarkupMissing = true;
      status(
        'The previous markup is unavailable. Clear the marks or replace the first source.'
      );
    }
  }
  loading = false;
  selected = sources.length ? 0 : -1;
  refresh();
})();
