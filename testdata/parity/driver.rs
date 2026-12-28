// Built with rustc against packages/terset-rs. Reads a request on stdin.
use std::io::Read;
use terset::*;

fn object(pairs: Vec<(&str, JsonValue)>) -> JsonValue {
    let mut o = JsonObject::new();
    for (key, value) in pairs {
        o.insert(key, value);
    }
    JsonValue::Object(o)
}

fn text(s: &str) -> JsonValue {
    JsonValue::from(s)
}

fn code(c: &str) -> JsonValue {
    object(vec![("code", text(c))])
}

fn records(rows: Vec<JsonObject>) -> JsonValue {
    JsonValue::Array(rows.into_iter().map(JsonValue::Object).collect())
}

fn field<'a>(v: &'a JsonValue, key: &str) -> &'a JsonValue {
    v.as_object().unwrap().get(key).unwrap()
}

fn list<'a>(v: &'a JsonValue, key: &str) -> &'a [JsonValue] {
    field(v, key).as_array().unwrap()
}

fn each(v: &JsonValue, key: &str, f: impl Fn(&JsonValue) -> JsonValue) -> JsonValue {
    JsonValue::Array(list(v, key).iter().map(f).collect())
}

fn columns(v: &JsonValue) -> Result<Vec<LogColumn>, LogError> {
    list(v, "columns").iter().map(LogColumn::try_from).collect()
}

fn encoded(v: &JsonValue, o: EncodeOptions) -> JsonValue {
    let plain = encode_with(v, o).unwrap();
    let both = encode_with_rules(v, o).unwrap();
    let rules = rules_for(&plain).unwrap();
    JsonValue::Array(vec![text(&plain), text(&rules), text(&both.text), text(&both.rules)])
}

fn main() {
    let mut data = String::new();
    std::io::stdin().read_to_string(&mut data).unwrap();
    let req = JsonValue::parse_json(&data).unwrap();
    let mut options = vec![
        EncodeOptions::with_profile(EncodeProfile::Compact),
        EncodeOptions::with_profile(EncodeProfile::Readable),
    ];
    options.extend(
        [
            FormatVersion::V1_0, FormatVersion::V1_1, FormatVersion::V1_2, FormatVersion::V1_3,
            FormatVersion::V1_4, FormatVersion::V1_5, FormatVersion::V1_6, FormatVersion::V1_7,
        ]
        .map(EncodeOptions::with_format),
    );
    let out = object(vec![
        ("rules", text(RULES)),
        ("values", each(&req, "values", |v| {
            JsonValue::Array(options.iter().map(|o| encoded(v, *o)).collect())
        })),
        ("texts", each(&req, "texts", |v| {
            let s = v.as_str().unwrap();
            match (decode(s), rules_for(s)) {
                (Ok(value), Ok(rules)) => object(vec![("value", value), ("rules", text(&rules))]),
                _ => code("error"),
            }
        })),
        ("logs", each(&req, "logs", |v| {
            let run = || {
                let o = LogOptions::try_from(field(v, "options"))?;
                append_log(&create_log(&columns(v)?, Some(&o))?, list(v, "records"))
            };
            match run() {
                Ok(s) => object(vec![("value", text(&s))]),
                Err(e) => code(e.code()),
            }
        })),
        ("logTexts", each(&req, "logTexts", |v| {
            let s = v.as_str().unwrap();
            match read_log(s) {
                Ok(log) => object(vec![
                    ("value", records(log.records)),
                    ("rules", text(&log_rules_for(s).unwrap())),
                ]),
                Err(e) => code(e.code()),
            }
        })),
        ("answers", each(&req, "answers", |v| {
            let cols = columns(v).unwrap();
            let o = if field(v, "compact").as_bool().unwrap() {
                WriteOptions::compact()
            } else {
                WriteOptions::default()
            };
            let prompt = write_prompt(&cols, Some(&o)).unwrap();
            let rows = match read_rows(field(v, "text").as_str().unwrap(), &cols, Some(&o)) {
                Ok(rows) => object(vec![("value", records(rows))]),
                Err(_) => code("error"),
            };
            JsonValue::Array(vec![object(vec![("value", text(&prompt))]), rows])
        })),
    ]);
    print!("{}", out.to_compact_json());
}
