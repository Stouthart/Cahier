// The looks test's bundle (build.go, not served): markdown.js's colors for a text, in JavaScriptCore's jsc
// (editor_test.go). looks(text) gives the classes the view puts on it, or the error that would switch them off.
import "./jsc-window.js";
import { EditorState } from "@codemirror/state";
import { ensureSyntaxTree } from "@codemirror/language";
import { markdown, decorate } from "./markdown.js";

globalThis.looks = (text) => {
  const st = EditorState.create({ doc: text, extensions: [markdown] });
  ensureSyntaxTree(st, st.doc.length, 5000);
  try {
    const out = [];
    for (let c = decorate(st).iter(); c.value; c.next()) out.push(c.value.spec.class + "@" + c.from + "-" + c.to);
    return out;
  } catch (e) {
    return ["error: " + e];
  }
};
