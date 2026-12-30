/* Regression test for freeswitch/spandsp#129.
 *
 * Renders a blank page with a page header at standard and fine resolution and
 * checks that ink reaches the right-hand end of the line, where the page
 * number is. The broken renderer doubles the glyph width, so the station ID
 * and page number fall off the page and the ink stops short.
 */
#include <stdio.h>
#include <string.h>
#include <tiffio.h>
#include <spandsp.h>

#define WIDTH 1728

static int check(int fine)
{
    unsigned char row[WIDTH/8] = {0};
    unsigned char buf[256];
    int rows = fine ? 400 : 200;
    int right = -1;
    int i, n;
    TIFF *tif;
    t4_tx_state_t *tx;
    t4_rx_state_t *rx;

    if ((tif = TIFFOpen("in.tif", "w")) == NULL)
        return 1;
    TIFFSetField(tif, TIFFTAG_IMAGEWIDTH, WIDTH);
    TIFFSetField(tif, TIFFTAG_IMAGELENGTH, rows);
    TIFFSetField(tif, TIFFTAG_BITSPERSAMPLE, 1);
    TIFFSetField(tif, TIFFTAG_SAMPLESPERPIXEL, 1);
    TIFFSetField(tif, TIFFTAG_COMPRESSION, COMPRESSION_CCITT_T6);
    TIFFSetField(tif, TIFFTAG_PHOTOMETRIC, PHOTOMETRIC_MINISWHITE);
    TIFFSetField(tif, TIFFTAG_ROWSPERSTRIP, rows);
    TIFFSetField(tif, TIFFTAG_XRESOLUTION, 204.0);
    TIFFSetField(tif, TIFFTAG_YRESOLUTION, fine ? 196.0 : 98.0);
    TIFFSetField(tif, TIFFTAG_RESOLUTIONUNIT, RESUNIT_INCH);
    for (i = 0; i < rows; i++)
        TIFFWriteScanline(tif, row, i, 0);
    TIFFClose(tif);

    tx = t4_tx_init(NULL, "in.tif", -1, -1);
    rx = t4_rx_init(NULL, "out.tif", T4_COMPRESSION_T6);
    if (tx == NULL || rx == NULL)
        return 1;
    t4_tx_set_header_info(tx, "Example Clinic");
    t4_tx_set_local_ident(tx, "+12505550100");
    t4_tx_set_tx_image_format(tx, T4_COMPRESSION_T6,
        T4_SUPPORT_WIDTH_215MM | T4_SUPPORT_LENGTH_A4 | T4_SUPPORT_LENGTH_UNLIMITED,
        T4_RESOLUTION_R8_STANDARD | T4_RESOLUTION_R8_FINE | T4_RESOLUTION_200_100 | T4_RESOLUTION_200_200, 0);
    if (t4_tx_start_page(tx))
        return 1;
    t4_rx_set_rx_encoding(rx, T4_COMPRESSION_T6);
    t4_rx_set_image_width(rx, WIDTH);
    t4_rx_set_x_resolution(rx, T4_X_RESOLUTION_R8);
    t4_rx_set_y_resolution(rx, fine ? T4_Y_RESOLUTION_FINE : T4_Y_RESOLUTION_STANDARD);
    t4_rx_start_page(rx);
    while ((n = t4_tx_get(tx, buf, sizeof(buf))) > 0 && !t4_rx_put(rx, buf, n))
        ;
    t4_rx_end_page(rx);
    t4_rx_free(rx);
    t4_tx_free(tx);

    if ((tif = TIFFOpen("out.tif", "r")) == NULL)
        return 1;
    for (i = 0; i < (fine ? 32 : 16); i++)
    {
        TIFFReadScanline(tif, row, i, 0);
        for (n = 0; n < WIDTH; n++)
            if ((row[n/8] & (0x80 >> (n%8))) && n > right)
                right = n;
    }
    TIFFClose(tif);
    printf("%s: rightmost header ink at x=%d: %s\n",
           fine ? "fine" : "standard", right, right > 1550 ? "ok" : "TRUNCATED");
    return right <= 1550;
}

int main(void)
{
    int bad = check(0);

    bad |= check(1);
    return bad;
}
