'use strict';
// Local platform selector. All links remain visible without JavaScript.
const picker = document.querySelector('#download-picker');
if (picker) {
  const tablist = picker.querySelector('.download-tabs');
  const tabs = [...tablist.querySelectorAll('[role=tab]')];
  const panels = [...picker.querySelectorAll('.platform-panel')];
  function select(index, focus = false) {
    tabs.forEach((tab, i) => {
      const active = i === index;
      tab.setAttribute('aria-selected', String(active));
      tab.tabIndex = active ? 0 : -1;
      panels[i].hidden = !active;
      panels[i].setAttribute('role', 'tabpanel');
      panels[i].setAttribute('aria-labelledby', tab.id);
    });
    if (focus) tabs[index].focus();
  }
  tabs.forEach((tab, index) => {
    tab.addEventListener('click', () => select(index));
    tab.addEventListener('keydown', event => {
      let next;
      if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (index + 1) % tabs.length;
      else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (index + tabs.length - 1) % tabs.length;
      else if (event.key === 'Home') next = 0;
      else if (event.key === 'End') next = tabs.length - 1;
      else return;
      event.preventDefault();
      select(next, true);
    });
  });
  select(0);
  tablist.hidden = false;
}
const copy = document.querySelector('#copy-install');
const command = document.querySelector('#install-command');
const status = document.querySelector('#copy-status');
if (copy && command && status) {
  copy.hidden = false;
  copy.addEventListener('click', async () => {
    // Only the visible download command is written, after an explicit click.
    // Never read the user's clipboard or start a download/execution.
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Unavailable');
      await navigator.clipboard.writeText(command.textContent);
      status.textContent = 'Download command copied.';
    } catch {
      status.textContent = 'Copy is unavailable. Select the command and copy it manually.';
    }
  });
}
