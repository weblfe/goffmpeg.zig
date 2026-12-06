/* Minimal C check: does this ffmpeg.dll open/probe the sample MP4 without Go? */
#include <stdio.h>
#include <string.h>
#include <libavformat/avformat.h>
#include <libavutil/cpu.h>

int main(int argc, char **argv) {
    setbuf(stdout, NULL);
    if (argc < 2) {
        fprintf(stderr, "usage: openprobe <file.mp4> [noinfo|nosimd|noinfo-nosimd]\n");
        return 2;
    }
    int noinfo = 0, nosimd = 0;
    for (int i = 2; i < argc; i++) {
        if (strcmp(argv[i], "noinfo") == 0) noinfo = 1;
        if (strcmp(argv[i], "nosimd") == 0) nosimd = 1;
    }
    if (nosimd) {
        av_force_cpu_flags(0);
        printf("cpu flags forced to 0\n");
    }

    av_log_set_level(AV_LOG_INFO);
    AVFormatContext *fmt = NULL;
    int ret = avformat_open_input(&fmt, argv[1], NULL, NULL);
    printf("avformat_open_input = %d\n", ret);
    if (ret < 0) {
        return 1;
    }
    printf("after open: nb_streams = %u\n", fmt->nb_streams);
    for (unsigned i = 0; i < fmt->nb_streams; i++) {
        AVCodecParameters *par = fmt->streams[i]->codecpar;
        printf("stream %u (open): type=%d codec=%d %dx%d fmt=%d\n",
               i, par->codec_type, par->codec_id, par->width, par->height, par->format);
    }

    if (!noinfo) {
        ret = avformat_find_stream_info(fmt, NULL);
        printf("avformat_find_stream_info = %d, nb_streams = %u\n", ret, fmt->nb_streams);
        for (unsigned i = 0; i < fmt->nb_streams; i++) {
            AVCodecParameters *par = fmt->streams[i]->codecpar;
            printf("stream %u (info): type=%d codec=%d %dx%d fmt=%d\n",
                   i, par->codec_type, par->codec_id, par->width, par->height, par->format);
        }
    }
    avformat_close_input(&fmt);
    printf("done\n");
    return 0;
}
