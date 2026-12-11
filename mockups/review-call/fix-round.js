(() => {
  const h = document.querySelector('.run-header');
  const row = document.createElement('div');
  row.style.cssText = 'display:flex;gap:.6rem;margin:.55rem 0 .15rem';
  row.innerHTML = '<button style="flex:1;margin:0;padding:.55rem .6rem;font-weight:600;background:var(--accent);border-color:var(--accent);color:var(--pico-primary-inverse,var(--surface))">Approve, commit and push</button>' +
    '<button class="secondary outline" style="flex:0 0 auto;margin:0;padding:.55rem 1rem">Not yet</button>';
  const info = document.createElement('div');
  info.style.cssText = 'margin:.45rem 0 0;padding:.45rem .6rem;border:1px solid var(--pico-muted-border-color);border-radius:.4rem;background:var(--surface);font-size:.8rem;line-height:1.45';
  info.innerHTML = '<div><b>Files</b> &nbsp;<code>login.go</code> +3 −2 &nbsp;<code>login_test.go</code> +15</div>' +
    '<div><b>Commit</b> &nbsp;Clear the cookie the way it was set (#584)</div>' +
    '<div><b>Pull request text</b> &nbsp;unchanged</div>';
  h.appendChild(info);
  h.appendChild(row);
  return 1;
})()
