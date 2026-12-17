import { assertEquals } from "jsr:@std/assert@1.0.19/equals";
import Ajv from "ajv";
import { envLinter } from "./env-lint.ts";
import { fr } from "../i18n/messages/fr.ts";
import { yamlSchemaDiagnostics } from "./yaml-schema-lint.ts";

Deno.test(
  "YAML diagnostics unescape JSON pointer segments before locating a value",
  () => {
    const source = "a/b~c: wrong\n";
    const validate = new Ajv().compile({
      type: "object",
      properties: { "a/b~c": { type: "number" } },
    });
    const { diagnostics } = yamlSchemaDiagnostics(
      source,
      validate,
      fr.editorDiagnostics,
    );
    assertEquals(diagnostics.length, 1);
    const [{ from, to, message }] = diagnostics;
    assertEquals(message, "/a~1b~0c: Type attendu : `number`.");
    assertEquals(source.slice(from, to), "wrong");
  },
);

Deno.test(
  "YAML and .env diagnostics localize messages without changing literal names",
  () => {
    const validate = new Ajv().compile({
      type: "object",
      required: ["API_TOKEN"],
    });
    assertEquals(
      yamlSchemaDiagnostics("{}", validate, fr.editorDiagnostics).diagnostics[0]
        .message,
      "Propriété obligatoire `API_TOKEN` manquante.",
    );
    assertEquals(
      yamlSchemaDiagnostics("key: [", validate, fr.editorDiagnostics)
        .diagnostics[0].message,
      "Syntaxe YAML non valide.",
    );
    const lint = envLinter(fr.editorDiagnostics);
    assertEquals(
      lint({
        state: { doc: { toString: () => "API_TOKEN=first\nAPI_TOKEN=second" } },
      })[0].message,
      "Variable d’environnement `API_TOKEN` en double.",
    );
  },
);
