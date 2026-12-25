import {Code, ConnectError, createClient, createRouterTransport} from "@connectrpc/connect";
import {describe, expect, it} from "vitest";
import {ResourceService} from "../../../gen/klados/v1/resource_pb";
import {isConflict, plainErrorMessages, rpcCode} from "../errors";
import {unwrapError} from "$lib/utils/async";

const CONFLICT =
  'updating apps.v1.deployments/web: Operation cannot be fulfilled on deployments.apps "web": the object has been modified; please apply your changes to the latest version and try again';

function failingClient(err: ConnectError) {
  const transport = createRouterTransport(
    ({service}) => {
      service(ResourceService, {
        updateResourceRaw: () => {
          throw err;
        },
      });
    },
    {transport: {interceptors: [plainErrorMessages]}},
  );
  return createClient(ResourceService, transport);
}

async function rejection(err: ConnectError): Promise<unknown> {
  return failingClient(err)
    .updateResourceRaw({})
    .then(
      () => undefined,
      (e: unknown) => e,
    );
}

describe("errors from the facade", () => {
  it("keep their code, typed, through the transport", async () => {
    const e = await rejection(new ConnectError(CONFLICT, Code.Aborted));
    expect(rpcCode(e)).toBe(Code.Aborted);
    expect(isConflict(e)).toBe(true);
  });

  it("recognise a conflict by code, never by message text", async () => {
    expect(isConflict(await rejection(new ConnectError("409 Conflict", Code.Unknown)))).toBe(false);
    expect(isConflict(new Error("409 Conflict"))).toBe(false);
    expect(rpcCode(new Error("x"))).toBeUndefined();
  });

  it("carry the server's text as their message, without connect's [code] prefix", async () => {
    expect(((await rejection(new ConnectError('not connected to "kind"', Code.Unknown))) as Error).message).toBe('not connected to "kind"');
    expect(((await rejection(new ConnectError(CONFLICT, Code.Aborted))) as Error).message).toBe(CONFLICT);
    expect(String(await rejection(new ConnectError("", Code.Unknown)))).toBe("ConnectError: Request failed");
  });
});

describe("unwrapError", () => {
  it("formats a Connect error as the server's text, whatever its code", () => {
    expect(unwrapError(new ConnectError('not connected to "kind"', Code.Unknown))).toBe('not connected to "kind"');
    expect(unwrapError(new ConnectError('configmaps "cfg" is forbidden', Code.PermissionDenied))).toBe('configmaps "cfg" is forbidden');
    expect(unwrapError(new ConnectError("", Code.Unknown))).toBe("Request failed");
  });
});
