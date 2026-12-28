// Usage: node driver.mjs <terset repo>. Reads a request on stdin.
import { pathToFileURL } from "node:url";
const t = await import(pathToFileURL(process.argv[2] + "/packages/terset/src/index.ts").href);

let data = "";
process.stdin.setEncoding("utf8");
for await (const chunk of process.stdin) data += chunk;
const req = JSON.parse(data);

const attempt = (run) => {
  try {
    return run();
  } catch (error) {
    if (error instanceof t.LogError) return { code: error.code };
    return { code: "error" };
  }
};
const formats = ["1.0", "1.1", "1.2", "1.3", "1.4", "1.5", "1.6", "1.7"];
const options = [{ profile: "compact" }, { profile: "readable" }, ...formats.map((format) => ({ format }))];

const out = {
  rules: t.RULES,
  values: req.values.map((v) => options.map((o) => {
    const both = t.encodeWithRules(v, o);
    return [t.encode(v, o), t.rulesFor(t.encode(v, o)), both.text, both.rules];
  })),
  texts: req.texts.map((text) => attempt(() => ({ value: t.decode(text), rules: t.rulesFor(text) }))),
  logs: req.logs.map(({ columns, options: o, records }) =>
    attempt(() => ({ value: t.appendLog(t.createLog(columns, o), records) }))),
  logTexts: req.logTexts.map((text) => attempt(() => ({ value: t.readLog(text).records, rules: t.logRulesFor(text) }))),
  answers: req.answers.map(({ columns, compact, text }) => {
    const o = compact ? { compact: true } : {};
    return [attempt(() => ({ value: t.writePrompt(columns, o) })), attempt(() => ({ value: t.readRows(text, columns, o) }))];
  }),
};
process.stdout.write(JSON.stringify(out));
