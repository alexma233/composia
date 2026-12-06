import { assertEquals } from "jsr:@std/assert@1.0.19/equals";
import Ajv from "ajv";
import { yamlSchemaDiagnostics } from "./yaml-schema-lint.ts";

Deno.test(
  "YAML diagnostics unescape JSON pointer segments before locating a value",
  () => {
    const source = "a/b~c: wrong\n";
    const validate = new Ajv().compile({
      properties: { "a/b~c": { type: "number" } },
    });
    const { diagnostics } = yamlSchemaDiagnostics(
      source,
      validate,
      () => "type",
    );
    assertEquals(diagnostics.length, 1);
    const [{ from, to }] = diagnostics;
    assertEquals(source.slice(from, to), "wrong");
  },
);
