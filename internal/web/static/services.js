// The Services page's form for adding a service: "Only in an emergency" is
// ticked for a paid one and not for a free one, until a person sets the box.
// Without this the box stays as the server rendered it.
(() => {
  const box = document.querySelector('.add-service input[name="emergency"]');
  if (!box) return;
  const paid = box.form.querySelector('input[name="cost"][value="paid"]');
  // A form sent back after a refusal may already differ: a person's choice.
  let touched = box.checked !== paid.checked;
  box.addEventListener('change', () => { touched = true; });
  box.form.addEventListener('change', (event) => {
    if (event.target.name === 'cost' && !touched) box.checked = paid.checked;
  });
})();

// A limit's handle on its bar: dragging it fills the box and typing moves it,
// and nothing is sent until Save. Without this the handle is not painted.
(() => {
  const rows = [...document.querySelectorAll('.pay-window')].filter((row) => row.querySelector('.pay-slide'));
  if (!rows.length) return;
  for (const row of rows) {
    const slide = row.querySelector('.pay-slide');
    const box = row.querySelector('input[name="stop"]');
    const at = row.querySelector('.pay-at');
    const unsaved = row.querySelector('.pay-unsaved');
    const track = slide.closest('.pay-track');
    const show = (value) => {
      track.style.setProperty('--at', value);
      at.textContent = `${value}%`;
      slide.setAttribute('aria-valuetext', `${value}%`);
    };
    const mark = () => {
      const saved = box.value !== '' && Number(box.value) === Number(box.defaultValue);
      const words = saved ? '' : 'Not saved.';
      if (unsaved.textContent !== words) unsaved.textContent = words;
    };
    slide.addEventListener('input', () => {
      box.value = slide.value;
      show(slide.value);
      mark();
    });
    // A value the box refuses leaves the handle where it was, but not the one
    // in the box to begin with: a program may report a fraction, which the
    // box's whole steps refuse.
    box.addEventListener('input', () => {
      if (box.validity.valid || box.value === box.defaultValue) {
        slide.value = box.value;
        show(box.value);
      }
      mark();
    });
    track.hidden = slide.hidden = at.hidden = false;
  }
  for (const el of document.querySelectorAll('.pay-legend, .pay-key-handle')) el.hidden = false;
  // Where every bar has a handle, it is the red mark the legend explains.
  for (const el of document.querySelectorAll('.pay-key-line')) el.hidden = true;
  document.querySelector('.sv').classList.add('slides');
})();
