package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/dinapappor/go-dashcam/audio"
	"github.com/dinapappor/go-dashcam/clock"
	"github.com/dinapappor/go-dashcam/config"
	"github.com/dinapappor/go-dashcam/gps"
	"github.com/dinapappor/go-dashcam/gps/pmtk"
	"github.com/dinapappor/go-dashcam/gps/ubx"
	"github.com/dinapappor/go-dashcam/overlay"
	"github.com/dinapappor/go-dashcam/recording"
	"github.com/dinapappor/go-dashcam/video"
	"github.com/dinapappor/go-dashcam/video/v4l2m2m"
)

func main() {
	cpuProfile := flag.String("cpuprofile", "", "write a CPU profile to this file")
	configFile := flag.String("config", "dashcam_config.json", "Config file to use")
	flag.Parse()

	if *cpuProfile != "" {
		stopProfile, err := startCPUProfile(*cpuProfile)
		if err != nil {
			log.Printf("Unable to start CPU profile: %v", err)
			return
		}
		defer func() {
			if err := stopProfile(); err != nil {
				log.Printf("Unable to close CPU profile: %v", err)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	dashcamConfig, err := config.ParseConfig(*configFile)

	if err != nil {
		log.Printf("Could not open config file %v", err)
		return
	}

	err = os.MkdirAll(dashcamConfig.OutputDirectory, 0755)

	if err != nil {
		log.Printf("Could not create output directory: %v", err)
		return
	}

	var audioConfigured bool
	var audioDevicePresent bool

	if dashcamConfig.AudioConfig != nil {
		audioConfigured = true
		audioDevicePresent = audio.Present(
			dashcamConfig.AudioConfig.Device,
			"/proc/asound",
			"/dev/snd",
		)
	}

	if audioConfigured && !audioDevicePresent {
		log.Printf("Mic %q not found, recording video only", dashcamConfig.AudioConfig.Device)
	}

	micOutput := micText(audioConfigured, audioDevicePresent)

	titleOverlayConfig := overlay.Config{
		Text:        dashcamConfig.DashcamTitle,
		FrameHeight: int(dashcamConfig.VideoConfig.Height),
	}

	dashcamTitleImageGray, dashcamTitleImageAlpha, err := overlay.RenderOverlay(titleOverlayConfig)

	if err != nil {
		log.Printf("Unable to create dashcam title: %v", err)
		return
	}

	bottomBarOverlayConfig := overlay.Config{
		Text:        barText(gps.Fix{}, dashcamConfig.SpeedUnit, time.Now(), clock.Synced(clock.TimesyncdMarker), micOutput),
		FrameHeight: int(dashcamConfig.VideoConfig.Height),
		Width:       int(dashcamConfig.VideoConfig.Width),
	}

	bottomBarImageGray, bottomBarImageAlpha, err := overlay.RenderOverlay(bottomBarOverlayConfig)

	if err != nil {
		log.Printf("Unable to create bottom bar: %v", err)
		return
	}

	var bottomBar atomic.Pointer[barImage]

	bottomBar.Store(
		&barImage{
			gray:  bottomBarImageGray,
			alpha: bottomBarImageAlpha,
		},
	)

	fixes := make(chan gps.Fix)

	go barLoop(ctx, &bottomBar, bottomBarOverlayConfig, dashcamConfig.SpeedUnit, micOutput, fixes)

	if dashcamConfig.GPSConfig != nil {
		gpsReader, err := openGPS(*dashcamConfig.GPSConfig)
		if err != nil {
			log.Printf("GPS disabled: %v", err)
		} else {
			// Configure a good base
			switch dashcamConfig.GPSConfig.Protocol {
			case "pmtk":
				err := pmtk.Configure(gpsReader)

				if err != nil {
					log.Printf("Unable to configure PMTK: %v", err)
				}
				// Try to set init time for PMTK to get faster fixes
				if clock.Synced(clock.TimesyncdMarker) && *dashcamConfig.GPSConfig.Aiding {
					err = pmtk.InitTime(gpsReader, time.Now())

					if err != nil {
						log.Printf("Unable to set initial time for gps(pmtk): %v", err)
					}
				}
			case "ubx":
				err := ubx.Configure(gpsReader)
				if err != nil {
					log.Printf("Unable to configure ubx: %v", err)
				}
				// Try to set init time for ubx to get faster fixes
				if clock.Synced(clock.TimesyncdMarker) && *dashcamConfig.GPSConfig.Aiding {
					err = ubx.InitTime(gpsReader, time.Now())

					if err != nil {
						log.Printf("Unable to set initial time for gps(ubx): %v", err)
					}
				}
			}
			gpsDone := make(chan struct{})
			// gps loop
			go func() {
				defer close(gpsDone)
				err := readGPS(
					ctx,
					gpsReader,
					fixes,
				)

				if err != nil {
					log.Printf("GPS stopped: %v", err)
				}
			}()

			defer func() {
				stop()
				<-gpsDone
			}()
		}
	}
	segmentDuration, err := dashcamConfig.GetSegmentDuration()

	if err != nil {
		log.Printf("Could not get segment duration: %v", err)
		return
	}

	// see if we have hardware mode (v4l2m2m). This is /dev/video11 on the pi's
	hardware := dashcamConfig.VideoConfig.Encoder == "v4l2m2m"

	// open the video device
	device, requestedFormat, err := openCamera(dashcamConfig.VideoConfig, hardware)

	if err != nil {
		log.Printf("Unable to open camera: %v", err)
		return
	}

	defer func() {
		if err := device.Close(); err != nil {
			log.Printf("Unable to close device: %v", err)
		}
	}()

	mode := recording.Continuous

	if dashcamConfig.VideoConfig.Segmented {
		mode = recording.Segmented
	}

	recordingConfig := recording.Config{
		Mode:            mode,
		SegmentDuration: segmentDuration,
		OutputDirectory: dashcamConfig.OutputDirectory,
		FrameRate:       dashcamConfig.VideoConfig.FrameRate,
		StreamCopy:      hardware,
	}

	outputArgs, err := recording.OutputArgs(recordingConfig, time.Now())
	if err != nil {
		log.Printf("Outputargs: %v", err)
		return
	}

	inputPixelFormat := video.YUV422

	if dashcamConfig.VideoConfig.PixelFormat == "YU12" {
		inputPixelFormat = video.YUV420
	}

	inputConfig := video.InputConfig{
		Width:       dashcamConfig.VideoConfig.Width,
		Height:      dashcamConfig.VideoConfig.Height,
		FrameRate:   dashcamConfig.VideoConfig.FrameRate,
		PixelFormat: inputPixelFormat,
	}

	var inputArgs []string

	if hardware {
		inputArgs, err = video.H264InputArgs(dashcamConfig.VideoConfig.FrameRate)
	} else {
		inputArgs, err = video.InputArgs(inputConfig)
	}

	if err != nil {
		log.Printf("InputArgs: %v", err)
		return
	}

	if hardware {
		outputArgs = append([]string{"-c:v", "copy", "-bsf:v", "h264_metadata=video_full_range_flag=1"}, outputArgs...)
	} else {
		outputArgs = append([]string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"}, outputArgs...)
	}

	if audioDevicePresent {
		audioIn, err := video.AudioInputArgs(dashcamConfig.AudioConfig.Device, dashcamConfig.AudioConfig.OffsetValue)

		if err != nil {
			log.Printf("Could not build audio input args: %v", err)
			return
		}

		inputArgs = append(video.VideoSyncArgs(), inputArgs...)
		inputArgs = append(audioIn, inputArgs...)
		outputArgs = append(video.AudioOutputArgs(), outputArgs...)
	}

	encoder, err := video.NewEncoder(inputArgs, outputArgs)

	if err != nil {
		log.Printf("Unable to start encoder: %v", err)
		return
	}

	monitorResult := make(chan error, 1)

	go func() {
		err := recording.Monitor(ctx, recordingConfig.OutputDirectory, 10*time.Second)
		if err != nil {
			// stop is from the context
			stop()
		}
		monitorResult <- err
	}()

	defer func() {
		stop()
		signal.Ignore(os.Interrupt)
		if err := <-monitorResult; err != nil {
			log.Printf("Recording monitor failed: %v", err)
		}
		if err = encoder.Close(); err != nil {
			log.Printf("FFmpeg did not finish correctly: %v", err)
		}
	}()

	var flipper *v4l2m2m.Flipper
	if hardware && dashcamConfig.VideoConfig.Rotation == 180 {
		flipper, err = openFlipper(requestedFormat)
		if err != nil {
			log.Printf("Unable to rotate, recording without rotation: %v", err)
		} else {
			defer func() {
				if err := flipper.Close(); err != nil {
					log.Printf("Flipper close: %v", err)
				}
			}()
		}
	}

	inputSlots := uint32(len(device.Buffers()))
	if flipper != nil {
		inputSlots = uint32(flipper.Buffers())
	}

	var hwEncoder *v4l2m2m.Encoder
	if hardware {
		hwEncoder, err = v4l2m2m.Open(v4l2m2m.Config{
			Device:           dashcamConfig.VideoConfig.EncoderDevice,
			Width:            dashcamConfig.VideoConfig.Width,
			Height:           dashcamConfig.VideoConfig.Height,
			Stride:           requestedFormat.PixFormat.Bytesperline,
			FrameRate:        dashcamConfig.VideoConfig.FrameRate,
			Bitrate:          dashcamConfig.VideoConfig.Bitrate,
			KeyframeInterval: int32(segmentDuration.Seconds() * float64(dashcamConfig.VideoConfig.FrameRate)),
			InputSlots:       inputSlots,
			OutputBuffers:    4,
		})
		if err != nil {
			log.Printf("Unable to open hardware encoder: %v", err)
			return
		}
		defer func() {
			if err := hwEncoder.Close(); err != nil {
				log.Printf("Hardware encoder close: %v", err)
			}
		}()
	}

	err = device.StreamOn()
	if err != nil {
		log.Printf("Unable to start stream: %v", err)
		return
	}

	if hardware {
		err = recordHardware(
			ctx,
			device,
			flipper,
			hwEncoder,
			encoder,
			requestedFormat,
			dashcamTitleImageGray,
			dashcamTitleImageAlpha,
			&bottomBar,
		)
	} else {
		err = recordSoftware(
			ctx,
			device,
			encoder,
			requestedFormat,
			dashcamConfig.VideoConfig.PixelFormat,
			inputConfig.PixelFormat,
			dashcamConfig.VideoConfig.Rotation,
			dashcamTitleImageGray,
			dashcamTitleImageAlpha,
			&bottomBar,
		)
	}

	if err != nil {
		log.Printf("Recording failed: %v", err)
	}
}
