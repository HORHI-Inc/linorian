import sys
from docx import Document
from docx.table import Table
from docx.text.paragraph import Paragraph


def iter_blocks(document):
    body = document.element.body
    for child in body.iterchildren():
        tag = child.tag.split('}')[-1]
        if tag == 'p':
            yield Paragraph(child, document)
        elif tag == 'tbl':
            yield Table(child, document)


def main(path: str, out_path: str) -> None:
    document = Document(path)
    lines = []
    for block in iter_blocks(document):
        if isinstance(block, Paragraph):
            text = block.text.strip()
            if not text:
                continue
            style = block.style.name if block.style is not None else ''
            prefix = f'[{style}] ' if style and style.lower().startswith(('heading', 'title')) else ''
            lines.append(prefix + text)
        else:
            lines.append('[TABLE]')
            for row in block.rows:
                cells = [c.text.strip().replace('\n', ' / ') for c in row.cells]
                lines.append(' | '.join(cells))
            lines.append('[/TABLE]')
    with open(out_path, 'w', encoding='utf-8') as handle:
        handle.write('\n'.join(lines))
    print(f'lines: {len(lines)}')


if __name__ == '__main__':
    main(sys.argv[1], sys.argv[2])
