import {expect, it} from "vitest";
import {Order} from "$lib/utils/order";

it("takes each answer but one that a newer answer overtook", () => {
  const order = new Order();
  const [first, second, third, fourth] = [order.ask(), order.ask(), order.ask(), order.ask()];
  expect(second()).toBe(true);
  expect(first()).toBe(false);
  expect(fourth()).toBe(true);
  expect(third()).toBe(false);
  expect(order.ask()()).toBe(true);
});
