'use strict';
// Install command: a guess from the visitor's system, always changeable.
// Only the visible command is ever copied, and only after an explicit click.
// Nothing is downloaded or run, and the clipboard is never read.
const code = document.querySelector('#install-command');
const copy = document.querySelector('#copy-install');
const status = document.querySelector('#copy-status');
const choices = [...document.querySelectorAll('.segments button')];

function choose(button) {
  choices.forEach(item => item.setAttribute('aria-pressed', String(item === button)));
  code.textContent = button.dataset.command;
  status.textContent = '';
}

// Android visitors get the APK button first, above the install command.
const android = document.querySelector('#android-download');
const androidHint = document.querySelector('#android-hint');
if (android && androidHint && /Android/i.test(navigator.userAgent)) {
  android.hidden = false;
  androidHint.hidden = false;
}

if (code && copy && status && choices.length) {
  const platform = navigator.userAgentData?.platform || navigator.platform || '';
  choose(choices.find(button => /win/i.test(platform) && button.textContent.includes('Windows')) || choices[0]);
  choices.forEach(button => button.addEventListener('click', () => choose(button)));

  copy.addEventListener('click', async () => {
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Unavailable');
      await navigator.clipboard.writeText(code.textContent);
      status.textContent = 'Copied.';
    } catch {
      status.textContent = 'Select the command and copy it yourself.';
    }
  });
}
