//go:build darwin && cgo && !nogui

#import <AppKit/AppKit.h>
#import <CoreText/CoreText.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>

static NSString *fontText(CFTypeRef value) {
    NSString *text = value && CFGetTypeID(value) == CFStringGetTypeID()
        ? [(NSString *)value copy] : nil;
    if (value) CFRelease(value);
    return [text autorelease];
}

static NSString *fontName(CTFontDescriptorRef descriptor, CFStringRef key) {
    return fontText(CTFontDescriptorCopyAttribute(descriptor, key));
}

static double variationAxis(CFDictionaryRef variation, uint32_t tag, double fallback) {
    if (!variation) return fallback;
    int64_t number = tag;
    CFNumberRef key = CFNumberCreate(NULL, kCFNumberSInt64Type, &number);
    CFNumberRef value = CFDictionaryGetValue(variation, key);
    double out = fallback;
    if (value && CFGetTypeID(value) == CFNumberGetTypeID()) {
        CFNumberGetValue(value, kCFNumberDoubleType, &out);
    }
    CFRelease(key);
    return out;
}

static int traitWeight(CTFontRef font) {
    const CGFloat native[] = {
        NSFontWeightUltraLight, NSFontWeightThin, NSFontWeightLight,
        NSFontWeightRegular, NSFontWeightMedium, NSFontWeightSemibold,
        NSFontWeightBold, NSFontWeightHeavy, NSFontWeightBlack
    };
    CFDictionaryRef traits = CTFontCopyTraits(font);
    CFNumberRef value = traits ? CFDictionaryGetValue(traits, kCTFontWeightTrait) : NULL;
    double weight = 0;
    if (value && CFGetTypeID(value) == CFNumberGetTypeID()) {
        CFNumberGetValue(value, kCFNumberDoubleType, &weight);
    }
    if (traits) CFRelease(traits);
    int best = 3;
    for (int i = 0; i < 9; ++i) {
        if (fabs(weight - native[i]) < fabs(weight - native[best])) {
            best = i;
        }
    }
    return (best + 1) * 100;
}

char *vaneInstalledFonts(void) {
    NSAutoreleasePool *pool = [[NSAutoreleasePool alloc] init];
    CTFontCollectionRef collection = CTFontCollectionCreateFromAvailableFonts(NULL);
    if (!collection) {
        [pool drain];
        return NULL;
    }
    CFArrayRef descriptors = CTFontCollectionCreateMatchingFontDescriptors(collection);
    CFRelease(collection);
    if (!descriptors) {
        [pool drain];
        return NULL;
    }
    NSMutableArray *faces = [NSMutableArray array];
    const double widths[] = {100, 50, 62.5, 75, 87.5, 100, 112.5, 125, 150, 200};
    for (CFIndex i = 0; i < CFArrayGetCount(descriptors); ++i) {
        CTFontDescriptorRef descriptor = (CTFontDescriptorRef)CFArrayGetValueAtIndex(descriptors, i);
        CFTypeRef downloadable = CTFontDescriptorCopyAttribute(descriptor, kCTFontDownloadableAttribute);
        CFTypeRef downloaded = CTFontDescriptorCopyAttribute(descriptor, kCTFontDownloadedAttribute);
        BOOL remote = downloadable && CFEqual(downloadable, kCFBooleanTrue)
            && downloaded && CFEqual(downloaded, kCFBooleanFalse);
        if (downloadable) CFRelease(downloadable);
        if (downloaded) CFRelease(downloaded);
        if (remote) continue;

        CTFontRef font = CTFontCreateWithFontDescriptor(descriptor, 0, NULL);
        if (!font) continue;
        NSString *family = fontName(descriptor, kCTFontFamilyNameAttribute);
        NSString *name = fontName(descriptor, kCTFontStyleNameAttribute);
        if (!family.length) family = fontText(CTFontCopyFamilyName(font));
        if (!name.length) name = fontText(CTFontCopyName(font, kCTFontSubFamilyNameKey));
        if (!family.length || !name.length || [family hasPrefix:@"."]) {
            CFRelease(font);
            continue;
        }

        CTFontSymbolicTraits traits = CTFontGetSymbolicTraits(font);
        double weight = traitWeight(font);
        double stretch = (traits & kCTFontCondensedTrait) ? 75 : ((traits & kCTFontExpandedTrait) ? 125 : 100);
        NSString *slope = (traits & kCTFontItalicTrait) ? @"italic" : @"normal";

        CFDataRef table = CTFontCopyTable(font, kCTFontTableOS2, kCTFontTableOptionNoOptions);
        if (table) {
            const UInt8 *p = CFDataGetBytePtr(table);
            if (CFDataGetLength(table) >= 8) {
                int w = (p[4] << 8) | p[5];
                int wd = (p[6] << 8) | p[7];
                if (w > 0 && w <= 1000) weight = w;
                if (wd > 0 && wd <= 9) stretch = widths[wd];
            }
            if (CFDataGetLength(table) >= 64 && (p[62] & 2)) {
                slope = @"oblique";
            }
            CFRelease(table);
        }

        CFDictionaryRef variation = CTFontCopyVariation(font);
        weight = variationAxis(variation, 'wght', weight);
        stretch = variationAxis(variation, 'wdth', stretch);
        if (variationAxis(variation, 'ital', 0) != 0) {
            slope = @"italic";
        } else if (variationAxis(variation, 'slnt', 0) != 0) {
            slope = @"oblique";
        }
        if (variation) CFRelease(variation);
        CFRelease(font);

        [faces addObject:@{
            @"family": family,
            @"name": name,
            @"weight": @(weight),
            @"style": slope,
            @"stretch": @(stretch),
        }];
    }
    CFRelease(descriptors);
    NSData *json = [NSJSONSerialization dataWithJSONObject:faces options:0 error:NULL];
    char *out = NULL;
    if (json) {
        out = malloc(json.length + 1);
        if (out) {
            memcpy(out, json.bytes, json.length);
            out[json.length] = 0;
        }
    }
    [pool drain];
    return out;
}
