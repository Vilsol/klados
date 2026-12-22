import { type DocumentOptions, parse, parseDocument, type ScalarTag, type SchemaOptions, stringify } from 'yaml'

// kubectl and the API machinery read YAML 1.1, this library writes and reads
// 1.2: 0644 is 420 for them and 644 here, and yes, on or 1_000 are no strings
// for them without quotes.

const octal: ScalarTag = {
  identify: (v) => Number.isInteger(v) && (v as number) >= 0,
  default: true,
  tag: 'tag:yaml.org,2002:int',
  format: 'OCT',
  test: /^[-+]?0[0-7]+$/,
  resolve: (s) => parseInt(s, 8),
  stringify: ({ value }) => `0${(value as number).toString(8)}`,
}

const reads: SchemaOptions & DocumentOptions = { customTags: (tags) => [octal, ...tags] }

/** Reads YAML as kubectl does. */
export const parseYaml = (text: string): unknown => parse(text, reads)

/** The same as a document that can be changed and written back. */
export const parseYamlDocument = (text: string) => parseDocument(text, reads)

/** Writes YAML that kubectl reads as what it was. */
export const toYaml = (value: unknown): string => stringify(value, { compat: 'yaml-1.1', indent: 2, indentSeq: true })
