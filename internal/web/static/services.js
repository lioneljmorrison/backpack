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
