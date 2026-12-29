// The wait test's bundle (build.go, not served): quiet.js's cases, for JavaScriptCore's jsc (editor_test.go). A note
// as a small world that moves one event a step; a step is a turn of the promise queue, as a fetch's or a timer's.
import { quiet, loaded } from "./quiet.js";

function world(events) {
  const w = { text: "a", unsaved: true, uploads: 0, saved: [] };
  w.step = async (n) => {
    for (let i = 0; i < n; i++) {
      await null;
      const e = events.shift();
      if (e) e(w);
    }
  };
  w.o = {
    uploading: () => w.uploads > 0,
    unsaved: () => w.unsaved,
    save: async () => {
      const t = w.text;
      w.unsaved = false;
      await w.step(3);
      w.saved.push(t);
      return true;
    },
    pause: () => w.step(1),
  };
  return w;
}
const start = (w) => w.uploads++;
const land = (w) => { w.uploads--; w.text += "[pic]"; w.unsaved = true; };
const none = () => {};

globalThis.quietCases = async () => {
  const out = {};
  // Done while a save goes, and a picture dropped meanwhile: the page is left with the picture's link saved.
  let w = world([none, start, none, none, land]);
  out.doneDuringSave = { ok: await quiet(w.o), saved: w.saved, uploads: w.uploads, unsaved: w.unsaved };
  // The Markdown view while its bundle loads, and an upload that begins then: the view gets the text with its link.
  w = world([none, start, none, none, land]);
  w.unsaved = false;
  const lib = await loaded(async () => { await w.step(3); return "lib"; }, { ...w.o, unsaved: () => false });
  out.switchDuringLoad = { lib, text: w.text, uploads: w.uploads };
  // A save that doesn't make it: no leaving.
  w = world([]);
  w.o.save = async () => false;
  out.failedSave = await quiet(w.o);
  return out;
};
