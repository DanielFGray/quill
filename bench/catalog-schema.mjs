import * as Schema from "../playground/node_modules/effect/dist/Schema.js";
import { isDateString, isUrl } from "../program/catalog/decode.mjs";

// Match program/catalog's JSON contract, including required nullable discount,
// HTTPS-only URLs and Date.parse strings. This is not upstream's Date codec.
const text = (max) => Schema.String.check(Schema.isBetweenLength(1, max));
const integer = (minimum, maximum) => Schema.Int.check(Schema.isBetween({ minimum, maximum }));
const date = Schema.String.check(Schema.makeFilter(isDateString));
const url = Schema.String.check(Schema.makeFilter(isUrl));
const Image = Schema.Struct({
  id: Schema.Int,
  created: date,
  title: text(100),
  type: Schema.Literals(["jpg", "png"]),
  size: Schema.Int.check(Schema.isGreaterThanOrEqualTo(0)),
  url,
});
const Rating = Schema.Struct({
  id: Schema.Int,
  stars: Schema.Number.check(Schema.isFinite(), Schema.isBetween({ minimum: 1, maximum: 5 })),
  title: text(100),
  text: text(1000),
  images: Schema.Array(Image),
});
export const Product = Schema.Struct({
  id: Schema.Int,
  created: date,
  title: text(100),
  brand: text(30),
  description: text(500),
  price: integer(1, 10000),
  discount: Schema.NullOr(integer(1, 100)),
  quantity: integer(0, 10),
  tags: Schema.Array(text(30)),
  images: Schema.Array(Image),
  ratings: Schema.Array(Rating),
});

export const decodeProduct = Schema.decodeUnknownResult(Product, { errors: "all" });
export const decodeCatalogJson = Schema.decodeUnknownSync(Schema.fromJsonString(Schema.Array(Product)));
