// The round-trip test's bundle (build.go, not served): md.js's parse and serialize, for JavaScriptCore's jsc.
import { parse, serialize } from "./md.js";

globalThis.roundtrip = (text) => serialize(parse(text));
