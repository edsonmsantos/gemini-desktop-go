Add-Type -AssemblyName System.Drawing

$png = 'D:\gemini-desktop-go\build\appicon.png'
$src = New-Object System.Drawing.Bitmap($png)
$sizes = 16,24,32,48,64,128,256
$out = 'D:\gemini-desktop-go\build\windows\icon.ico'

$entries = @()
foreach ($s in $sizes) {
    $bmp = New-Object System.Drawing.Bitmap($s, $s, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::HighQuality
    $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
    $g.CompositingQuality = [System.Drawing.Drawing2D.CompositingQuality]::HighQuality
    $g.Clear([System.Drawing.Color]::Transparent)
    $g.DrawImage($src, 0, 0, $s, $s)
    $g.Dispose()

    $dib = New-Object System.IO.MemoryStream
    $bw = New-Object System.IO.BinaryWriter($dib)
    $bw.Write([UInt32]40)
    $bw.Write([Int32]$s)
    $bw.Write([Int32]($s * 2))
    $bw.Write([UInt16]1)
    $bw.Write([UInt16]32)
    $bw.Write([UInt32]0)
    $bw.Write([UInt32]($s * $s * 4))
    $bw.Write([Int32]0)
    $bw.Write([Int32]0)
    $bw.Write([UInt32]0)
    $bw.Write([UInt32]0)
    for ($y = $s - 1; $y -ge 0; $y--) {
        for ($x = 0; $x -lt $s; $x++) {
            $c = $bmp.GetPixel($x, $y)
            $bw.Write([byte]$c.B)
            $bw.Write([byte]$c.G)
            $bw.Write([byte]$c.R)
            $bw.Write([byte]$c.A)
        }
    }
    $maskRow = [math]::Ceiling($s / 32.0) * 4
    for ($y = 0; $y -lt $s; $y++) {
        for ($i = 0; $i -lt $maskRow; $i++) { $bw.Write([byte]0) }
    }
    $bw.Flush()
    $entries += ,@($s, $dib.ToArray())
    $bw.Dispose()
    $dib.Dispose()
    $bmp.Dispose()
}

$ms = New-Object System.IO.MemoryStream
$w = New-Object System.IO.BinaryWriter($ms)
$w.Write([UInt16]0)
$w.Write([UInt16]1)
$w.Write([UInt16]$entries.Count)
$offset = 6 + 16 * $entries.Count
foreach ($e in $entries) {
    $s = [int]$e[0]
    $dim = if ($s -ge 256) { 0 } else { $s }
    $w.Write([Byte]$dim); $w.Write([Byte]$dim); $w.Write([Byte]0); $w.Write([Byte]0)
    $w.Write([UInt16]1); $w.Write([UInt16]32)
    $w.Write([UInt32]$e[1].Length); $w.Write([UInt32]$offset)
    $offset += $e[1].Length
}
foreach ($e in $entries) { $w.Write($e[1]) }
$w.Flush()
[System.IO.File]::WriteAllBytes($out, $ms.ToArray())
$w.Dispose()
$ms.Dispose()
$src.Dispose()

"ico BMP/DIB regravado: $out ($((Get-Item $out).Length) bytes, $($entries.Count) frames)"
