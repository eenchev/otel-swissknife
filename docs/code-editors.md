# Code editors

The code editors of the UI color the syntax and have a **Format** button. The editors are:

| Editor | Language |
| --- | --- |
| **Composer** (OTLP request) | JSON |
| **Transforms** (statements and conditions of a step) | OTTL |
| **Test a Collector** (Collector config) | YAML |
| **Traces > Tail sampling** (policies) | YAML |
| **Agents** (remote config) | YAML |

The **Agents** page also colors the effective config of an agent. The JSON view of a captured item is also colored.

## Colors

The editor shows these parts in different colors:

- Keys (JSON keys and YAML keys).
- Strings and plain YAML values.
- Numbers and durations, for example `10s`.
- Keywords: `true`, `false`, `null`, and the OTTL words `where`, `and`, `or`, `not` and `nil`.
- OTTL function names, for example `set` and `IsMatch`.
- OTTL paths, for example `span.name` and `attributes`. They have the key color.
- OTTL enums, for example `SEVERITY_NUMBER_INFO`. They have the number color.
- Operators and punctuation.
- Comments (`# ...`).
- References: `${env:NAME}` and `${file:/path}` in YAML, and Composer placeholders such as `{{trace_id}}`.

The colors follow the light theme and the dark theme. The red and yellow underlines of the lint stay on top of the colors.

## Format

To format the text, click **Format** under the editor, or push **Shift+Alt+F** in the editor.

- **JSON**: The editor parses the text and writes it again with an indent of 2 spaces.
- **YAML**: The editor parses the text and writes it again with an indent of 2 spaces. The comments stay. The UI loads the YAML parser at the first format.
- **OTTL**: The editor formats each line. It puts one space around operators and around `where`, `and`, `or` and `not`, and one space after each comma. It removes the other spaces outside strings.

If the text does not parse, the text does not change. A red message under the editor tells what is wrong.
