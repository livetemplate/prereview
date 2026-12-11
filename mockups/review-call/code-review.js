(() => {
  const h = document.querySelector('.run-header');
  const row = document.createElement('div');
  row.style.cssText = 'display:flex;gap:.6rem;margin:.55rem 0 .15rem';
  row.innerHTML = '<button style="flex:1;margin:0;padding:.55rem .6rem;font-weight:600;background:var(--accent);border-color:var(--accent);color:var(--pico-primary-inverse,var(--surface))">Approve and commit</button>' +
    '<button class="secondary outline" style="flex:0 0 auto;margin:0;padding:.55rem 1rem">Not yet</button>';
  h.appendChild(row);
  const note = h.querySelector('.run-header-note');
  note.textContent = 'Comment on a line to send the work back. Not yet stops the run, with the work kept.';
  return 1;
})()
