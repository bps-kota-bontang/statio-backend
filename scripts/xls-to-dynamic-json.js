const XLSX = require("xlsx");

async function main() {
  const chunks = [];
  for await (const chunk of process.stdin) chunks.push(chunk);
  const workbook = XLSX.read(Buffer.concat(chunks), { type: "buffer" });
  if (workbook.SheetNames.length !== 1) {
    throw new Error("Expected one sheet for one table/year");
  }
  const sheet = workbook.Sheets[workbook.SheetNames[0]];
  if (!sheet["!ref"]) throw new Error("Spreadsheet is empty");
  const range = XLSX.utils.decode_range(sheet["!ref"]);
  const headerMerge = (sheet["!merges"] || []).some(
    (m) => m.s.r === 0 && m.s.c === 0 && m.e.r === 1 && m.e.c === 0,
  );
  if (!headerMerge || range.e.r < 2 || range.e.c < 1) {
    throw new Error("Expected Statio matrix export with two header rows and one label column; flat 3+ dimension exports are not supported");
  }
  const rows = [];
  for (let r = 2; r <= range.e.r; r++) {
    const row = [];
    for (let c = 1; c <= range.e.c; c++) {
      const cell = sheet[XLSX.utils.encode_cell({ r, c })];
      if (!cell || cell.v === null || cell.v === undefined ||
          (typeof cell.v === "string" && cell.v.trim() === "")) {
        row.push(null);
      } else {
        if (cell.t !== "n" && cell.t !== "s") {
          throw new Error(`Unsupported cell type at ${XLSX.utils.encode_cell({ r, c })}`);
        }
        row.push(String(cell.v));
      }
    }
    rows.push(row);
  }
  process.stdout.write(JSON.stringify(rows));
}

main().catch((error) => {
  console.error(error.message);
  process.exitCode = 1;
});
