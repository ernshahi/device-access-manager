import { Alert, Button, Code, FileInput, Group, List, Loader, Modal, Stack, Text } from "@mantine/core";
import { IconFileTypeCsv } from "@tabler/icons-react";
import { useState } from "react";
import { checkDevices, importDevices, type ImportCheck } from "../api";
import { useAction } from "../hooks";

const largest = 9_000_000; // bytes; the gateway takes a little more

/** Reads a CSV file, says what it would change, and does it once confirmed. */
export function ImportDevices({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const [file, setFile] = useState<File | null>(null);
  const [csv, setCSV] = useState("");
  const [result, setResult] = useState<ImportCheck | null>(null);
  const [wrong, setWrong] = useState("");
  const [busy, setBusy] = useState(false);
  const act = useAction();

  async function choose(f: File | null) {
    setFile(f);
    setResult(null);
    setWrong("");
    if (!f) return;
    if (f.size > largest) return setWrong("This file is too large. Split it into files of up to 20,000 devices.");
    setBusy(true);
    try {
      // Reading it as anything else would silently spoil passwords.
      const text = new TextDecoder("utf-8", { fatal: true }).decode(await f.arrayBuffer());
      setCSV(text);
      await act(async () => setResult(await checkDevices(text)));
    } catch {
      setWrong("This file cannot be read. In a spreadsheet, save it as “CSV UTF-8”.");
    }
    setBusy(false);
  }

  async function save(r: ImportCheck) {
    setBusy(true);
    const worked = await act(() => importDevices(csv, r), "The devices are imported.");
    setBusy(false);
    if (worked) return onDone();
    setFile(null); // so that the same file can be chosen and checked again
    setResult(null);
  }

  const nothing = result && !result.wrong && result.added + result.changed === 0;
  return (
    <Modal
      opened
      centered
      size="lg"
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          Import devices
        </Text>
      }
    >
      <Stack>
        <Text>The first line of the file names the columns, in any order:</Text>
        <Code block>name,address,username,password,host_key,vendor,site,owner</Code>
        <Text size="sm" c="dimmed">
          New devices need the first five. For devices that are already here, leave out the columns that stay the same. Devices that are not in the file stay as they
          are.
        </Text>
        <FileInput
          label="CSV file"
          placeholder="Choose a file"
          accept=".csv,text/csv"
          leftSection={<IconFileTypeCsv size={18} />}
          clearable
          disabled={busy}
          value={file}
          onChange={choose}
        />
        {busy && <Loader size="sm" aria-label="Working" />}
        {wrong && <Alert color="red">{wrong}</Alert>}
        {result && result.wrong > 0 && (
          <Alert color="red" title={result.wrong === 1 ? "One line has a problem" : `${result.wrong} lines have problems`}>
            <Text size="sm">Correct the file and choose it again. Nothing has been changed.</Text>
            <List size="sm" mt="xs">
              {result.problems.map((p, i) => (
                <List.Item key={i}>
                  Line {p.line}: {p.text}
                </List.Item>
              ))}
            </List>
            {result.wrong > result.problems.length && <Text size="sm">Only the first {result.problems.length} are shown.</Text>}
          </Alert>
        )}
        {result && !result.wrong && (
          <Alert color={nothing ? "gray" : "blue"} title={nothing ? "Nothing in this file is new" : "The file is fine"}>
            {result.added} to add, {result.changed} to change, {result.unchanged} already the same.
          </Alert>
        )}
        <Text size="sm" c="dimmed">
          Delete the file afterwards if it has passwords in it.
        </Text>
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>
            Cancel
          </Button>
          <Button disabled={!result || result.wrong > 0 || !!nothing} loading={busy} onClick={() => result && save(result)}>
            Import
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}
