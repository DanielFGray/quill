import { expect, test } from "@playwright/test";
import { checkExample, openFixture } from "./checks";

for (const draws of [false, true]) {
  test(`embedded prelude operators run in the ${draws ? "frame" : "Worker"}`, async ({ page }) => {
    await checkExample(
      page,
      {
        title: "Prelude operators",
        summary: "Split and compose",
        order: 0,
        draws,
        checks: [{ kind: "outcome", exit: "success" }],
      },
      () =>
        openFixture(page, {
          files: [
            {
              name: "project/main.quill",
              source: `import "quill/prelude"
f : int -> string = x -> if x == 6 then "six" else "other"
g : int -> int = x -> x * 2
main = ok({ composed: (f * g)(3), split: "str" / "" })`,
            },
          ],
          active: "project/main.quill",
          host: "",
          modules: [],
          draws,
        }),
    );
    await expect(page.getByRole("region", { name: "Run output" })).toContainText("six");
  });
}
