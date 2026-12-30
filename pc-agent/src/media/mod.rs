//! Video encoding for the captured screen.
//!
//! H.264 via openh264: it is bundled and built from source, so the agent stays
//! a single self-contained binary with no system codec libraries to install.
//! H.264 also gives the widest browser support for the WebRTC track.

use std::fmt;

use openh264::encoder::{Encoder, EncoderConfig, FrameType};
use openh264::formats::{RgbaSliceU8, YUVBuffer};

use crate::capture::Frame;

#[derive(Debug, Clone, Copy)]
pub struct EncodeSettings {
    pub bitrate_bps: u32,
    pub fps: u32,
}

impl Default for EncodeSettings {
    fn default() -> Self {
        Self {
            bitrate_bps: 2_000_000,
            fps: 15,
        }
    }
}

pub struct EncodedFrame {
    pub data: Vec<u8>,
    /// True for a keyframe: a controller joining mid-session needs one before
    /// it can decode anything.
    pub keyframe: bool,
}

impl fmt::Debug for EncodedFrame {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("EncodedFrame")
            .field("bytes", &self.data.len())
            .field("keyframe", &self.keyframe)
            .finish()
    }
}

pub struct VideoEncoder {
    inner: Encoder,
    width: u32,
    height: u32,
}

impl VideoEncoder {
    pub fn new(width: u32, height: u32, settings: EncodeSettings) -> Result<Self, EncodeError> {
        // H.264 needs even dimensions; the screen is 1440x900 here, but a
        // controller may ask for any size, so odd values are rejected instead
        // of silently cropping.
        if width == 0 || height == 0 || width % 2 != 0 || height % 2 != 0 {
            return Err(EncodeError::InvalidSize(width, height));
        }
        let config = EncoderConfig::new()
            .bitrate(openh264::encoder::BitRate::from_bps(settings.bitrate_bps))
            .max_frame_rate(openh264::encoder::FrameRate::from_hz(settings.fps as f32));
        let inner = Encoder::with_api_config(openh264::OpenH264API::from_source(), config)
            .map_err(|e| EncodeError::Unavailable(e.to_string()))?;
        Ok(Self {
            inner,
            width,
            height,
        })
    }

    pub fn size(&self) -> (u32, u32) {
        (self.width, self.height)
    }

    /// Encodes one captured frame. The returned packet is a complete access
    /// unit ready for the RTP packetiser.
    pub fn encode(&mut self, frame: &Frame) -> Result<EncodedFrame, EncodeError> {
        if frame.width != self.width || frame.height != self.height {
            return Err(EncodeError::SizeMismatch {
                expected: (self.width, self.height),
                got: (frame.width, frame.height),
            });
        }
        let rgba = RgbaSliceU8::new(&frame.rgba, (self.width as usize, self.height as usize));
        let yuv = YUVBuffer::from_rgba8_source(rgba);
        let bitstream = self
            .inner
            .encode(&yuv)
            .map_err(|e| EncodeError::Failed(e.to_string()))?;
        let keyframe = matches!(bitstream.frame_type(), FrameType::IDR | FrameType::I);
        let data = bitstream.to_vec();
        if data.is_empty() {
            return Err(EncodeError::Failed(
                "энкодер вернул пустой кадр".to_string(),
            ));
        }
        Ok(EncodedFrame { data, keyframe })
    }

    /// Forces the next frame to be a keyframe, so a controller that just joined
    /// does not have to wait for the periodic one.
    pub fn request_keyframe(&mut self) {
        self.inner.force_intra_frame();
    }
}

#[derive(Debug)]
pub enum EncodeError {
    InvalidSize(u32, u32),
    SizeMismatch {
        expected: (u32, u32),
        got: (u32, u32),
    },
    Unavailable(String),
    Failed(String),
}

impl fmt::Display for EncodeError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            EncodeError::InvalidSize(w, h) => {
                write!(
                    f,
                    "неподдерживаемый размер кадра {w}x{h}: нужны чётные стороны"
                )
            }
            EncodeError::SizeMismatch { expected, got } => {
                write!(f, "кадр {got:?} не совпадает с настроенным {expected:?}")
            }
            EncodeError::Unavailable(reason) => write!(f, "энкодер недоступен: {reason}"),
            EncodeError::Failed(reason) => write!(f, "кодирование не удалось: {reason}"),
        }
    }
}

impl std::error::Error for EncodeError {}

/// A moving gradient, so frames differ and the encoder has something to encode.
#[cfg(test)]
pub(crate) fn test_frame(width: u32, height: u32, step: u8) -> Frame {
    let mut rgba = vec![0u8; (width * height * 4) as usize];
    for y in 0..height {
        for x in 0..width {
            let i = ((y * width + x) * 4) as usize;
            rgba[i] = ((x + step as u32) % 256) as u8;
            rgba[i + 1] = ((y + step as u32) % 256) as u8;
            rgba[i + 2] = step;
            rgba[i + 3] = 255;
        }
    }
    Frame {
        width,
        height,
        rgba,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn encodes_frames_with_a_keyframe_first() {
        let mut encoder = VideoEncoder::new(320, 240, EncodeSettings::default()).expect("encoder");
        let first = encoder
            .encode(&test_frame(320, 240, 0))
            .expect("first frame");
        assert!(first.keyframe, "the first frame must be a keyframe");
        assert!(
            first.data.len() > 100,
            "suspiciously small keyframe: {}",
            first.data.len()
        );

        for step in 1..4u8 {
            let frame = encoder.encode(&test_frame(320, 240, step)).expect("frame");
            assert!(!frame.data.is_empty());
        }
    }

    #[test]
    fn forced_keyframe_is_requested() {
        let mut encoder = VideoEncoder::new(320, 240, EncodeSettings::default()).expect("encoder");
        encoder.encode(&test_frame(320, 240, 0)).expect("first");
        for step in 1..3u8 {
            encoder.encode(&test_frame(320, 240, step)).expect("frame");
        }
        encoder.request_keyframe();
        let forced = encoder.encode(&test_frame(320, 240, 9)).expect("forced");
        assert!(forced.keyframe, "requested keyframe did not arrive");
    }

    /// Decoding the packet back proves the bitstream is real H.264 and not
    /// merely non-empty bytes.
    #[test]
    fn encoded_output_decodes_to_the_same_size() {
        use openh264::decoder::Decoder;
        use openh264::formats::YUVSource;

        let mut encoder = VideoEncoder::new(320, 240, EncodeSettings::default()).expect("encoder");
        let packet = encoder.encode(&test_frame(320, 240, 0)).expect("frame");

        let mut decoder = Decoder::new().expect("decoder");
        let decoded = decoder
            .decode(&packet.data)
            .expect("decode")
            .expect("picture");
        assert_eq!(decoded.dimensions(), (320, 240));
    }

    #[test]
    fn rejects_odd_or_zero_sizes() {
        assert!(matches!(
            VideoEncoder::new(321, 240, EncodeSettings::default()),
            Err(EncodeError::InvalidSize(321, 240))
        ));
        assert!(matches!(
            VideoEncoder::new(0, 240, EncodeSettings::default()),
            Err(EncodeError::InvalidSize(0, 240))
        ));
    }

    #[test]
    fn rejects_a_frame_of_the_wrong_size() {
        let mut encoder = VideoEncoder::new(320, 240, EncodeSettings::default()).expect("encoder");
        let wrong = test_frame(160, 120, 0);
        assert!(matches!(
            encoder.encode(&wrong),
            Err(EncodeError::SizeMismatch { .. })
        ));
    }
}
