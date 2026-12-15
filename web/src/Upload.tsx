// A file chosen from the computer, read as text: a rows file or a workflow
// file, for the screens that take one.

// TextUpload is a button that opens the computer's file chooser and hands
// the chosen file's text to onText.
export function TextUpload({ label, accept, onText }: { label: string; accept: string; onText: (text: string) => void }) {
  return (
    <label className="btn quiet small upload">
      {label}
      <input
        type="file"
        accept={accept}
        onChange={async (e) => {
          const file = e.target.files?.[0];
          if (file) {
            onText(await file.text());
          }
          e.target.value = ""; // the same file chosen again is read again
        }}
      />
    </label>
  );
}
