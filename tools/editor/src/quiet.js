// quiet is the editor's wait before it leaves the page or changes views: it answers true once no file is on its way
// in (uploading) and every edit is saved (unsaved, save), both looked at again after each wait, so an upload begun
// while a save goes, or a save made needed by an upload's link, is waited for too; false as soon as a save doesn't
// make it. What follows it, leaving or the change of view, runs at once after it, with no wait between: nothing
// can start in between (a drop or a paste is an event of its own).
export async function quiet({ uploading, unsaved, save, pause }) {
  for (;;) {
    while (uploading()) await pause();
    if (unsaved()) {
      if (!(await save())) return false;
      continue;
    }
    if (!uploading()) return true;
  }
}

// loaded is what load gives (the Markdown view's bundle), once it's there and the editor is quiet: an upload that
// begins or ends while it loads is in the text the view then shows.
export async function loaded(load, o) {
  const lib = await load();
  return (await quiet(o)) ? lib : null;
}
